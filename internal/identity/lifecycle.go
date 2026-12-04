package identity

import (
	"context"
	"errors"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// What closing and bringing back can say went wrong.
var (
	ErrConfirm   = errors.New("to close it, confirm with the organization's slug")
	ErrNotClosed = errors.New("only a closed organization that's still kept can be brought back")
)

// LifecycleHandler serves LifecycleService, the contract in lifecycle.proto.
type LifecycleHandler struct {
	store *PostgresStore
	flows client.Client
}

// NewLifecycleHandler returns a LifecycleHandler. It signals workflows through flows.
func NewLifecycleHandler(store *PostgresStore, flows client.Client) *LifecycleHandler {
	return &LifecycleHandler{store: store, flows: flows}
}

// GetOrganizationState says where the caller's organization is in its life.
func (h *LifecycleHandler) GetOrganizationState(
	ctx context.Context, _ *identityv1.GetOrganizationStateRequest,
) (*identityv1.GetOrganizationStateResponse, error) {
	org, ok := tenant.From(ctx)
	if !ok {
		return nil, coded(tenant.ErrNoTenant)
	}
	row, err := h.store.q.GetOrganization(ctx, org)
	if err != nil {
		return nil, err
	}
	holds, err := h.store.Holds(ctx, org)
	if err != nil {
		return nil, err
	}
	state := stateOf(row, "")
	for _, hold := range holds {
		// The customer reads which hold, and our words about it. Not staff's.
		state.Holds = append(state.Holds, &identityv1.Hold{Kind: hold.Kind, Explained: hold.Explained})
	}
	return &identityv1.GetOrganizationStateResponse{Organization: state}, nil
}

// ListMyOrganizations is every organization the caller is in.
func (h *LifecycleHandler) ListMyOrganizations(
	ctx context.Context, _ *identityv1.ListMyOrganizationsRequest,
) (*identityv1.ListMyOrganizationsResponse, error) {
	user, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := h.store.MyOrganizations(ctx, user)
	if err != nil {
		return nil, err
	}
	res := &identityv1.ListMyOrganizationsResponse{}
	for _, row := range rows {
		res.Organizations = append(res.Organizations, stateOf(db.Organization{
			ID: row.ID, Name: row.Name, Slug: row.Slug, State: row.State,
			StateChangedAt: row.StateChangedAt, KeptUntil: row.KeptUntil,
		}, row.Role))
	}
	return res, nil
}

// CloseOrganization closes the caller's organization: it moves to closing,
// and its offboarding is written down to start, in one transaction.
func (h *LifecycleHandler) CloseOrganization(
	ctx context.Context, req *identityv1.CloseOrganizationRequest,
) (*identityv1.CloseOrganizationResponse, error) {
	org, ok := tenant.From(ctx)
	if !ok {
		return nil, coded(tenant.ErrNoTenant)
	}
	row, err := h.store.CloseOrganization(ctx, org, req.GetConfirm())
	if err != nil {
		return nil, coded(err)
	}
	return &identityv1.CloseOrganizationResponse{Organization: stateOf(row, "")}, nil
}

// ReopenOrganization brings the caller's closed organization back: its
// offboarding hears it as a signal, and runs the way back up.
func (h *LifecycleHandler) ReopenOrganization(
	ctx context.Context, _ *identityv1.ReopenOrganizationRequest,
) (*identityv1.ReopenOrganizationResponse, error) {
	org, ok := tenant.From(ctx)
	if !ok {
		return nil, coded(tenant.ErrNoTenant)
	}
	row, err := h.store.q.GetOrganization(ctx, org)
	if err != nil {
		return nil, err
	}
	if State(row.State) != Closed {
		return nil, coded(ErrNotClosed)
	}
	err = h.flows.SignalWorkflow(ctx, tenancy.OffboardingID(org), "", tenancy.SignalReopen, nil)
	if gone := new(serviceerror.NotFound); errors.As(err, &gone) {
		return nil, coded(ErrNotClosed) // its grace period ended a moment ago
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	// Who asked is in the trail. The workflow brings it back, as Pulse.
	err = tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		target := audit.Target{Kind: "organization", ID: org.String(), Name: row.Name}
		return audit.Record(ctx, tx, events.IdentityAudit, "organization.reopen_requested", target)
	})
	if err != nil {
		return nil, err
	}
	return &identityv1.ReopenOrganizationResponse{Organization: stateOf(row, "")}, nil
}

// CloseOrganization moves the organization to closing, when confirm is its
// slug, and writes down that its offboarding must start.
func (s *PostgresStore) CloseOrganization(
	ctx context.Context, org uuid.UUID, confirm string,
) (db.Organization, error) {
	var row db.Organization
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		current, err := q.GetOrganization(ctx, org)
		if err != nil {
			return err
		}
		if confirm != current.Slug {
			return ErrConfirm
		}
		if err := s.closing(ctx, tx, org, "closed by an owner", time.Now()); err != nil {
			return err
		}
		row, err = q.GetOrganization(ctx, org)
		return err
	})
	return row, err
}

// MyOrganizations reads the person's memberships as the person: no
// organization's tenant, and their own user, so the only rows the policies
// let through are theirs.
func (s *PostgresStore) MyOrganizations(
	ctx context.Context, user uuid.UUID,
) ([]db.ListMyOrganizationsRow, error) {
	var rows []db.ListMyOrganizationsRow
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) (err error) {
		const as = `SELECT set_config('app.tenant_id', $1, true), set_config('app.user_id', $2, true)`
		if _, err := tx.Exec(ctx, as, uuid.Nil().String(), user.String()); err != nil {
			return err
		}
		rows, err = s.q.WithTx(tx).ListMyOrganizations(ctx, user)
		return err
	})
	return rows, err
}

// stateOf is an organization the way the contract says it.
func stateOf(row db.Organization, role string) *identityv1.OrganizationState {
	o := &identityv1.OrganizationState{
		Id: row.ID.String(), Name: row.Name, Slug: row.Slug, State: row.State,
		Since: timestamppb.New(row.StateChangedAt), Role: role,
	}
	if row.KeptUntil != nil {
		o.KeptUntil = timestamppb.New(*row.KeptUntil)
	}
	return o
}
