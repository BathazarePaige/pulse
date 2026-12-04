package identity

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A Hold is one reason an organization is suspended. Each kind has an owner,
// and only its owner puts it on or lifts it. An organization is active again
// only when no hold is left.
type Hold string

const (
	Unpaid    Hold = "unpaid"    // billing: an invoice nobody has paid
	Abuse     Hold = "abuse"     // staff: a breach of our terms
	Legal     Hold = "legal"     // staff: a court or a regulator told us to
	Requested Hold = "requested" // the customer's owner: a pause they asked for
)

// Explained is what the customer reads about each hold: words chosen for
// them, never the reason staff wrote down.
var Explained = map[Hold]string{
	Unpaid:    "An invoice is unpaid. Paying it brings everything back at once.",
	Abuse:     "Pulse suspended this account for a breach of our terms. Reply to our email to talk to us.",
	Legal:     "Pulse suspended this account because the law requires it. We'll be in touch.",
	Requested: "Your owner paused this account. They can start it again at any time.",
}

// ErrHeld means a hold can't be lifted by whoever asked: it isn't theirs.
var ErrHeld = errors.New("that hold isn't theirs to place or lift")

// PutOn places a hold on an organization, as whoever ctx says, and suspends it
// if it's active. A hold that's on already changes nothing.
func (s *PostgresStore) PutOn(
	ctx context.Context, org uuid.UUID, h Hold, why, by string, at time.Time,
) error {
	return tenant.InTx(tenant.With(ctx, org), s.db, func(tx pgx.Tx) error {
		return s.putOn(ctx, tx, org, h, why, by, at)
	})
}

// Lift takes a hold off an organization, as whoever ctx says.
func (s *PostgresStore) Lift(ctx context.Context, org uuid.UUID, h Hold, why string, at time.Time) error {
	return tenant.InTx(tenant.With(ctx, org), s.db, func(tx pgx.Tx) error {
		return s.lift(ctx, tx, org, h, why, at)
	})
}

func (s *PostgresStore) putOn(
	ctx context.Context, tx pgx.Tx, org uuid.UUID, h Hold, why, by string, at time.Time,
) error {
	const place = `INSERT INTO holds (tenant_id, kind, reason, placed_by, placed_at)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (tenant_id, kind) DO NOTHING`
	tag, err := tx.Exec(ctx, place, org, h, why, by, at)
	if err != nil || tag.RowsAffected() == 0 {
		return err // or on already
	}
	// The customer's trail says which hold, and who: why stays with us.
	hold := audit.Target{Kind: "hold", ID: string(h), Name: string(h)}
	if err := audit.Record(ctx, tx, events.IdentityAudit, "hold.placed", hold); err != nil {
		return err
	}
	_, err = s.move(ctx, tx, org, Suspended, "on hold: "+string(h), at, nil)
	if errors.Is(err, ErrMove) {
		return nil // closing or closed: the hold waits, in case it comes back
	}
	return err
}

func (s *PostgresStore) lift(
	ctx context.Context, tx pgx.Tx, org uuid.UUID, h Hold, why string, at time.Time,
) error {
	tag, err := tx.Exec(ctx, "DELETE FROM holds WHERE tenant_id = $1 AND kind = $2", org, h)
	if err != nil || tag.RowsAffected() == 0 {
		return err // not on: nothing to lift
	}
	// Why it's lifted is for the customer to read too.
	hold := audit.Target{Kind: "hold", ID: string(h), Name: string(h)}
	err = audit.Record(ctx, tx, events.IdentityAudit, "hold.lifted", hold, audit.Changed("reason", "", why))
	if err != nil {
		return err
	}
	var left int
	err = tx.QueryRow(ctx, "SELECT count(*) FROM holds WHERE tenant_id = $1", org).Scan(&left)
	if err != nil || left > 0 {
		return err // another reason still holds it
	}
	_, err = s.move(ctx, tx, org, Active, "no hold left", at, nil)
	if errors.Is(err, ErrMove) {
		return nil
	}
	return err
}

// Holds returns the holds on an organization, the oldest first.
func (s *PostgresStore) Holds(ctx context.Context, org uuid.UUID) ([]*identityv1.Hold, error) {
	var holds []*identityv1.Hold
	err := tenant.InTx(tenant.With(ctx, org), s.db, func(tx pgx.Tx) (err error) {
		holds, err = s.holds(ctx, tx, org)
		return err
	})
	return holds, err
}

func (s *PostgresStore) holds(ctx context.Context, tx pgx.Tx, org uuid.UUID) ([]*identityv1.Hold, error) {
	const list = `SELECT kind, reason, placed_by, placed_at FROM holds
		WHERE tenant_id = $1 ORDER BY placed_at`
	rows, err := tx.Query(ctx, list, org)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*identityv1.Hold, error) {
		var h identityv1.Hold
		var at time.Time
		err := row.Scan(&h.Kind, &h.Reason, &h.PlacedBy, &at)
		h.Explained, h.PlacedAt = Explained[Hold(h.Kind)], timestamppb.New(at)
		return &h, err
	})
}

// Standing is the handler for billing's word on an organization: an invoice
// is unpaid, or it's paid. That's billing's hold, and only billing's, so
// paying an old invoice never lifts a hold that somebody else placed.
func (s *PostgresStore) Standing(ctx context.Context, tx pgx.Tx, e events.Event) error {
	ctx = audit.AsPulse(ctx, "billing")
	if e.Type == events.AccountSuspended {
		return s.putOn(ctx, tx, e.Tenant, Unpaid, "an invoice is unpaid", "billing", e.Time)
	}
	return s.lift(ctx, tx, e.Tenant, Unpaid, "the open invoice is paid", e.Time)
}
