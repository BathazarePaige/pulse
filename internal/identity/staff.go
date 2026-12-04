package identity

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// StaffHandler serves identity's StaffService: what Pulse's own staff may ask
// about any organization, and do to it. The contract asks a staff permission
// of every call, and only admin's tokens can carry one. A member of staff has
// no tenant, so each call names the organization, the one place a service
// takes the tenant from a request.
type StaffHandler struct {
	store *PostgresStore
}

// NewStaffHandler returns identity's handler for staff.
func NewStaffHandler(store *PostgresStore) *StaffHandler {
	return &StaffHandler{store: store}
}

// FindOrganizations looks for organizations across every tenant.
func (h *StaffHandler) FindOrganizations(
	ctx context.Context, req *identityv1.FindOrganizationsRequest,
) (*identityv1.FindOrganizationsResponse, error) {
	q := strings.TrimSpace(req.GetQuery())
	if len(q) < 3 {
		return nil, invalid("query must be at least three characters")
	}
	rows, err := h.store.db.Query(ctx, "SELECT * FROM find_organizations($1, 20)", q)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*identityv1.Found, error) {
		var f identityv1.Found
		var id uuid.UUID
		var owner *string
		err := row.Scan(&id, &f.Name, &f.Slug, &f.State, &owner)
		f.Id = id.String()
		if owner != nil {
			f.Owner = *owner
		}
		return &f, err
	})
	return &identityv1.FindOrganizationsResponse{Organizations: found}, err
}

// DescribeOrganization is one organization, as identity knows it. That a
// member of staff looked is written in the organization's own trail.
func (h *StaffHandler) DescribeOrganization(
	ctx context.Context, req *identityv1.DescribeOrganizationRequest,
) (*identityv1.DescribeOrganizationResponse, error) {
	org, err := orgOf(req.GetOrganizationId())
	if err != nil {
		return nil, err
	}
	res := &identityv1.DescribeOrganizationResponse{}
	err = tenant.InTx(tenant.With(ctx, org), h.store.db, func(tx pgx.Tx) error {
		row, err := h.store.q.WithTx(tx).GetOrganization(ctx, org)
		if err != nil {
			return err
		}
		res.Organization = stateOf(row, "")
		if res.Organization.Holds, err = h.store.holds(ctx, tx, org); err != nil {
			return err
		}
		if res.Moves, err = lastMoves(ctx, tx, org); err != nil {
			return err
		}
		if res.Members, err = teamOf(ctx, tx, org); err != nil {
			return err
		}
		target := audit.Target{Kind: "organization", ID: org.String(), Name: row.Name}
		return audit.Record(ctx, tx, events.IdentityAudit, "organization.viewed", target)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, connect.NewError(connect.CodeNotFound, ErrNotFound)
	}
	return res, err
}

// lastMoves is an organization's last five moves, the newest first.
func lastMoves(ctx context.Context, tx pgx.Tx, org uuid.UUID) ([]*identityv1.Move, error) {
	const last = `SELECT from_state, to_state, reason, at FROM organization_moves
		WHERE tenant_id = $1 ORDER BY at DESC LIMIT 5`
	rows, err := tx.Query(ctx, last, org)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*identityv1.Move, error) {
		var m identityv1.Move
		var at time.Time
		err := row.Scan(&m.From, &m.To, &m.Reason, &at)
		m.At = timestamppb.New(at)
		return &m, err
	})
}

// teamOf is everybody on an organization's team, and their role.
func teamOf(ctx context.Context, tx pgx.Tx, org uuid.UUID) ([]*identityv1.TeamMember, error) {
	const all = `SELECT m.email, coalesce(m.role, r.name) FROM members m
		LEFT JOIN roles r ON r.id = m.role_id WHERE m.tenant_id = $1 ORDER BY m.created_at`
	rows, err := tx.Query(ctx, all, org)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*identityv1.TeamMember, error) {
		var m identityv1.TeamMember
		return &m, row.Scan(&m.Email, &m.Role)
	})
}

func orgOf(id string) (uuid.UUID, error) {
	org, err := uuid.Parse(id)
	if err != nil || org == uuid.Nil() {
		return uuid.UUID{}, invalid("organization_id must be an organization's ID")
	}
	return org, nil
}

// staffHolds is the holds staff own. Billing owns unpaid, and the customer
// owns requested: staff can neither place them nor lift them.
var staffHolds = map[Hold]bool{Abuse: true, Legal: true}

// PlaceHold suspends an organization for a reason staff own.
func (h *StaffHandler) PlaceHold(
	ctx context.Context, req *identityv1.PlaceHoldRequest,
) (*identityv1.PlaceHoldResponse, error) {
	org, hold, why, err := holdOf(req.GetOrganizationId(), req.GetKind(), req.GetReason())
	if err != nil {
		return nil, err
	}
	who, _ := authn.From(ctx)
	if err := h.store.PutOn(ctx, org, hold, why, who.Name, time.Now()); err != nil {
		return nil, coded(err)
	}
	state, err := h.state(ctx, org)
	return &identityv1.PlaceHoldResponse{Organization: state}, err
}

// LiftHold takes staff's hold off an organization.
func (h *StaffHandler) LiftHold(
	ctx context.Context, req *identityv1.LiftHoldRequest,
) (*identityv1.LiftHoldResponse, error) {
	org, hold, why, err := holdOf(req.GetOrganizationId(), req.GetKind(), req.GetReason())
	if err != nil {
		return nil, err
	}
	if err := h.store.Lift(ctx, org, hold, why, time.Now()); err != nil {
		return nil, coded(err)
	}
	state, err := h.state(ctx, org)
	return &identityv1.LiftHoldResponse{Organization: state}, err
}

// state is an organization as staff see it, with its holds.
func (h *StaffHandler) state(ctx context.Context, org uuid.UUID) (*identityv1.OrganizationState, error) {
	row, err := h.store.q.GetOrganization(ctx, org)
	if err != nil {
		return nil, err
	}
	state := stateOf(row, "")
	state.Holds, err = h.store.Holds(ctx, org)
	return state, err
}

// holdOf reads a request about one of staff's holds.
func holdOf(id, kind, why string) (uuid.UUID, Hold, string, error) {
	org, err := orgOf(id)
	switch {
	case err != nil:
		return org, "", "", err
	case !staffHolds[Hold(kind)]:
		return org, "", "", connect.NewError(connect.CodePermissionDenied, ErrHeld)
	case strings.TrimSpace(why) == "":
		return org, "", "", invalid("reason is required: what happened, and the ticket")
	}
	return org, Hold(kind), why, nil
}

// StartAccess writes down that a member of staff is working inside an
// organization, and why, and until when. Its owners hear about it.
func (h *StaffHandler) StartAccess(
	ctx context.Context, req *identityv1.StartAccessRequest,
) (*identityv1.StartAccessResponse, error) {
	if strings.TrimSpace(req.GetReason()) == "" || req.GetAccessId() == "" {
		return nil, invalid("an access needs its ID, and a reason")
	}
	access := &identityv1.Access{
		AccessId: req.GetAccessId(), Reason: req.GetReason(), Until: req.GetUntil(),
		Permissions: req.GetPermissions(),
	}
	err := h.access(ctx, req.GetOrganizationId(), events.AccessStarted, access,
		audit.Changed("reason", "", req.GetReason()),
		audit.Changed("until", "", req.GetUntil().AsTime().Format(time.RFC3339)),
		audit.Changed("permissions", "", strings.Join(req.GetPermissions(), " ")))
	return &identityv1.StartAccessResponse{}, err
}

// EndAccess writes down that the access is over.
func (h *StaffHandler) EndAccess(
	ctx context.Context, req *identityv1.EndAccessRequest,
) (*identityv1.EndAccessResponse, error) {
	access := &identityv1.Access{AccessId: req.GetAccessId(), Reason: req.GetReason()}
	err := h.access(ctx, req.GetOrganizationId(), events.AccessEnded, access,
		audit.Changed("reason", "", req.GetReason()))
	return &identityv1.EndAccessResponse{}, err
}

// access records a start or an end in the organization's trail, and
// announces it, in one transaction.
func (h *StaffHandler) access(
	ctx context.Context, id, subject string, a *identityv1.Access, changes ...audit.Change,
) error {
	org, err := orgOf(id)
	if err != nil {
		return err
	}
	who, _ := authn.From(ctx)
	a.Staff = who.Name
	action := map[string]string{events.AccessStarted: "access.started", events.AccessEnded: "access.ended"}
	return tenant.InTx(tenant.With(ctx, org), h.store.db, func(tx pgx.Tx) error {
		target := audit.Target{Kind: "access", ID: a.GetAccessId(), Name: who.Name}
		err := audit.Record(ctx, tx, events.IdentityAudit, action[subject], target, changes...)
		if err != nil {
			return err
		}
		return events.Add(ctx, tx, subject, a)
	})
}
