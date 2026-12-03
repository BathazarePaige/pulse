package identity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A State is where an organization is in its life. Each one is something the
// gateway or a person acts on.
type State string

const (
	SettingUp State = "setting_up" // signed up: every service is getting it ready
	Active    State = "active"     // everything works
	Suspended State = "suspended"  // an invoice is unpaid: it can see its bill, and pay it
	Closing   State = "closing"    // closed a moment ago: every service is letting go
	Closed    State = "closed"     // closed and kept: an owner can bring it back
	Expired   State = "expired"    // kept long enough: its data is due for deletion
	Failed    State = "failed"     // its setup couldn't finish, and was undone
	Erased    State = "erased"     // deleted for good: a tombstone, and the report of what went
)

// moves is every move an organization can make. Anything else is a bug, or
// news that's too late.
var moves = map[State][]State{
	SettingUp: {Active, Failed},
	Active:    {Suspended, Closing},
	Suspended: {Active, Closing},
	Closing:   {Closed},
	Closed:    {Active, Expired},
	Expired:   {Erased},
}

// ErrMove is a move that isn't in the table.
var ErrMove = errors.New("an organization can't make that move")

// CanMove reports whether an organization may go from one state to another.
func CanMove(from, to State) bool {
	return slices.Contains(moves[from], to)
}

// Move moves an organization to a state, for a reason, as of the moment at.
// Where it is already, nothing happens, so a step that runs twice is fine.
func (s *PostgresStore) Move(ctx context.Context, org uuid.UUID, to State, why string, at time.Time) error {
	return s.Keep(ctx, org, to, why, at, nil)
}

// Keep is Move to closed: until is when the organization stops being kept.
func (s *PostgresStore) Keep(
	ctx context.Context, org uuid.UUID, to State, why string, at time.Time, until *time.Time,
) error {
	return tenant.InTx(tenant.With(ctx, org), s.db, func(tx pgx.Tx) error {
		_, err := s.move(ctx, tx, org, to, why, at, until)
		return err
	})
}

// move is Keep, inside a transaction that's already the organization's. It
// says whether the organization moved.
func (s *PostgresStore) move(
	ctx context.Context, tx pgx.Tx, org uuid.UUID, to State, why string, at time.Time, until *time.Time,
) (bool, error) {
	q := s.q.WithTx(tx)
	row, err := q.LockOrganization(ctx, org)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	from := State(row.State)
	if from == to || at.Before(row.StateChangedAt) {
		return false, nil // there already, or news older than the last move
	}
	if !CanMove(from, to) {
		return false, fmt.Errorf("%w: %s to %s", ErrMove, from, to)
	}
	err = q.SetState(ctx, db.SetStateParams{
		ID: org, State: string(to), StateChangedAt: at, KeptUntil: until,
	})
	if err != nil {
		return false, err
	}
	err = q.AddMove(ctx, db.AddMoveParams{
		TenantID: org, FromState: string(from), ToState: string(to), Reason: why, At: at,
	})
	if err != nil {
		return false, err
	}
	// Every move is a fact the other services may want: it goes out through the outbox.
	err = events.Add(ctx, tx, events.OrganizationChanged, &identityv1.OrganizationChanged{
		State: string(to), Previous: string(from), Reason: why,
	})
	if err != nil {
		return false, err
	}
	// And it's in the organization's own trail, with whoever made it.
	target := audit.Target{Kind: "organization", ID: org.String(), Name: row.Name}
	return true, audit.Record(ctx, tx, events.IdentityAudit, "organization."+became[to], target,
		audit.Changed("state", from, to), audit.Changed("reason", "", why))
}

// became is the action a move to each state is recorded as.
var became = map[State]string{
	Active: "activated", Suspended: "suspended", Closing: "closing", Closed: "closed",
	Expired: "expired", Failed: "setup_failed",
}

// Expire moves an organization to expired, and writes down that its erasure
// must start, in the same transaction.
func (s *PostgresStore) Expire(ctx context.Context, org uuid.UUID, why string, at time.Time) error {
	return tenant.InTx(tenant.With(ctx, org), s.db, func(tx pgx.Tx) error {
		moved, err := s.move(ctx, tx, org, Expired, why, at, nil)
		if err != nil || !moved {
			return err
		}
		return s.q.WithTx(tx).AddWorkflowStart(ctx, db.AddWorkflowStartParams{
			OrganizationID: org, Workflow: erase, Reason: why,
		})
	})
}

// Standing is the handler for billing's word on an organization: suspended for
// an unpaid invoice, or paid up again. Both are moves in the same table, so a
// closed organization that pays an old invoice stays closed.
func (s *PostgresStore) Standing(ctx context.Context, tx pgx.Tx, e events.Event) error {
	to, why := Active, "the open invoice is paid"
	if e.Type == events.AccountSuspended {
		to, why = Suspended, "an invoice is unpaid"
	}
	ctx = audit.AsPulse(ctx, "billing")
	_, err := s.move(ctx, tx, e.Tenant, to, why, e.Time, nil)
	if errors.Is(err, ErrMove) {
		return nil // not a move it can make from where it is now
	}
	return err
}

// Ended is the handler for a subscription that billing has canceled: by its
// owner at the end of a period, or after an invoice that was never paid. The
// organization closes, the same way as when an owner closes it.
func (s *PostgresStore) Ended(ctx context.Context, tx pgx.Tx, e events.Event) error {
	ctx = audit.AsPulse(ctx, "billing")
	err := s.closing(ctx, tx, e.Tenant, "its subscription ended", e.Time)
	if errors.Is(err, ErrMove) {
		return nil // setting up, closing, or closed already: nothing more to close
	}
	return err
}

// closing moves an organization to closing, and writes down that its
// offboarding must start, in the transaction it's given.
func (s *PostgresStore) closing(
	ctx context.Context, tx pgx.Tx, org uuid.UUID, why string, at time.Time,
) error {
	moved, err := s.move(ctx, tx, org, Closing, why, at, nil)
	if err != nil || !moved {
		return err
	}
	return s.q.WithTx(tx).AddWorkflowStart(ctx, db.AddWorkflowStartParams{
		OrganizationID: org, Workflow: offboarding, Reason: why,
	})
}
