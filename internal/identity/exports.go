package identity

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// What asking for a copy, or opening one, can say went wrong.
var (
	ErrExporting   = errors.New("a copy is being made already: it'll be ready soon")
	ErrTooMany     = errors.New("three copies a day at most: try again tomorrow")
	ErrNoExport    = errors.New("there's no such copy")
	ErrNotReady    = errors.New("this copy isn't ready yet")
	ErrExpiredCopy = errors.New("this copy has expired, and it's deleted")
)

// perDay is how many copies an organization may ask for in a day. A copy
// reads every row it has, in every service: it's the most expensive thing
// anybody can ask Pulse for.
const perDay = 3

// ExportHandler serves ExportService, the contract in exports.proto.
type ExportHandler struct {
	store *PostgresStore
}

// NewExportHandler returns an ExportHandler.
func NewExportHandler(store *PostgresStore) *ExportHandler {
	return &ExportHandler{store: store}
}

// RequestExport writes down that a copy is wanted, and that its workflow
// must start, in one transaction, and records who asked.
func (h *ExportHandler) RequestExport(
	ctx context.Context, _ *identityv1.RequestExportRequest,
) (*identityv1.RequestExportResponse, error) {
	org, ok := tenant.From(ctx)
	if !ok {
		return nil, coded(tenant.ErrNoTenant)
	}
	who, _ := authn.From(ctx)
	user, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var x exportRow
	err = tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		const ask = `INSERT INTO exports (tenant_id, requested_by, email) VALUES ($1, $2, $3)
			RETURNING ` + exportColumns
		rows, _ := tx.Query(ctx, ask, org, user, who.Name)
		x, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[exportRow])
		if pgErr := new(pgconn.PgError); errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrExporting
		}
		if err != nil {
			return err
		}
		var today int
		const recent = `SELECT count(*) FROM exports
			WHERE tenant_id = $1 AND requested_at > now() - interval '1 day'`
		if err := tx.QueryRow(ctx, recent, org).Scan(&today); err != nil {
			return err
		}
		if today > perDay {
			return ErrTooMany
		}
		start := db.AddWorkflowStartParams{OrganizationID: org, Workflow: copies, Trace: telemetry.Traceparent(ctx)}
		if err := h.store.q.WithTx(tx).AddWorkflowStart(ctx, start); err != nil {
			return err
		}
		target := audit.Target{Kind: "export", ID: x.ID.String()}
		return audit.Record(ctx, tx, events.IdentityAudit, "export.requested", target)
	})
	if err != nil {
		return nil, exportCoded(err)
	}
	return &identityv1.RequestExportResponse{Export: x.proto()}, nil
}

// ListExports is the organization's copies, newest first.
func (h *ExportHandler) ListExports(
	ctx context.Context, _ *identityv1.ListExportsRequest,
) (*identityv1.ListExportsResponse, error) {
	res := &identityv1.ListExportsResponse{}
	err := tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		const list = `SELECT ` + exportColumns + ` FROM exports ORDER BY id DESC LIMIT 20`
		rows, _ := tx.Query(ctx, list)
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[exportRow])
		for _, x := range all {
			res.Exports = append(res.Exports, x.proto())
		}
		return err
	})
	return res, exportCoded(err)
}

// GetExport is where one copy stands.
func (h *ExportHandler) GetExport(
	ctx context.Context, req *identityv1.GetExportRequest,
) (*identityv1.GetExportResponse, error) {
	var x exportRow
	err := tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		var err error
		x, err = oneExport(ctx, tx, req.GetId())
		return err
	})
	if err != nil {
		return nil, exportCoded(err)
	}
	return &identityv1.GetExportResponse{Export: x.proto()}, nil
}

// OpenExport is a download starting. The copy must be the caller's
// organization's, and ready, and the download goes in the audit trail in
// the same transaction that says yes.
func (h *ExportHandler) OpenExport(
	ctx context.Context, req *identityv1.OpenExportRequest,
) (*identityv1.OpenExportResponse, error) {
	var res *identityv1.OpenExportResponse
	err := tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		x, err := oneExport(ctx, tx, req.GetId())
		switch {
		case err != nil:
			return err
		case x.Status == "expired" || x.ExpiresAt != nil && !time.Now().Before(*x.ExpiresAt):
			return ErrExpiredCopy
		case x.Status != "ready":
			return ErrNotReady
		}
		var slug string
		const slugOf = "SELECT slug FROM organizations WHERE id = $1"
		if err := tx.QueryRow(ctx, slugOf, x.Org).Scan(&slug); err != nil {
			return err
		}
		res = &identityv1.OpenExportResponse{
			File: *x.File, Bytes: *x.Bytes, Sha256: *x.SHA256,
			Name: fmt.Sprintf("pulse-%s-%s.zip", slug, x.ReadyAt.UTC().Format(time.DateOnly)),
		}
		target := audit.Target{Kind: "export", ID: x.ID.String()}
		return audit.Record(ctx, tx, events.IdentityAudit, "export.downloaded", target)
	})
	if err != nil {
		return nil, exportCoded(err)
	}
	return res, nil
}

// exportRow is a row of exports.
type exportRow struct {
	ID          uuid.UUID
	Org         uuid.UUID
	By          uuid.UUID
	Email       string
	Status      string
	RequestedAt time.Time
	ReadyAt     *time.Time
	ExpiresAt   *time.Time
	File        *string
	Bytes       *int64
	SHA256      *string
	Error       *string
}

const exportColumns = `id, tenant_id, requested_by, email, status, requested_at, ready_at, expires_at,
	file, bytes, sha256, error`

func oneExport(ctx context.Context, tx pgx.Tx, id string) (exportRow, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return exportRow{}, ErrNoExport
	}
	rows, _ := tx.Query(ctx, `SELECT `+exportColumns+` FROM exports WHERE id = $1`, parsed)
	x, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[exportRow])
	if errors.Is(err, pgx.ErrNoRows) {
		return x, ErrNoExport
	}
	return x, err
}

func (x exportRow) proto() *identityv1.Export {
	stamp := func(t *time.Time) *timestamppb.Timestamp {
		if t == nil {
			return nil
		}
		return timestamppb.New(*t)
	}
	p := &identityv1.Export{
		Id: x.ID.String(), Status: x.Status, RequestedBy: x.Email,
		RequestedAt: timestamppb.New(x.RequestedAt), ReadyAt: stamp(x.ReadyAt),
		ExpiresAt: stamp(x.ExpiresAt),
	}
	if x.Bytes != nil {
		p.Bytes, p.Sha256 = *x.Bytes, *x.SHA256
	}
	if x.Error != nil {
		p.Error = *x.Error
	}
	return p
}

// exportCoded is coded, with what only copies can say.
func exportCoded(err error) error {
	switch {
	case errors.Is(err, ErrExporting), errors.Is(err, ErrNotReady), errors.Is(err, ErrExpiredCopy):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, ErrTooMany):
		return connect.NewError(connect.CodeResourceExhausted, err)
	case errors.Is(err, ErrNoExport):
		return connect.NewError(connect.CodeNotFound, err)
	}
	return coded(err)
}

// requested is the copy an organization asked for, that hasn't started.
func (s *PostgresStore) requested(ctx context.Context, org uuid.UUID) (exportRow, error) {
	var x exportRow
	err := tenant.InTx(tenant.With(ctx, org), s.db, func(tx pgx.Tx) error {
		const find = `SELECT ` + exportColumns + ` FROM exports WHERE status = 'requested'`
		rows, _ := tx.Query(ctx, find)
		var err error
		x, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[exportRow])
		return err
	})
	return x, err
}

// moveExport moves a copy from one status to another, and sets whatever
// else the move says. It does nothing when the copy has moved on already.
func (s *PostgresStore) moveExport(
	ctx context.Context, x tenancy.Export, from, to, set string, args ...any,
) error {
	return tenant.InTx(tenant.With(ctx, x.Org), s.db, func(tx pgx.Tx) error {
		move := "UPDATE exports SET status = $2" + set + " WHERE id = $1 AND status = ANY($3)"
		_, err := tx.Exec(ctx, move, append([]any{x.ID, to, []string{from, to}}, args...)...)
		return err
	})
}

// tenancyExport is what every step of a copy's workflow is given.
func tenancyExport(x exportRow, name string, life time.Duration) tenancy.Export {
	return tenancy.Export{
		ID: x.ID, Org: x.Org, Name: name, By: x.Email, At: x.RequestedAt, Life: life,
		Dir: "exports/" + x.Org.String() + "/" + x.ID.String(),
	}
}
