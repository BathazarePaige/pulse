package notify

import (
	"context"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/erasure"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Steps is notify's part of a tenant's life: who to write to, what we write,
// and the webhook endpoints. An email can't be unsent, so each one is written
// down once, with the same record our consumers keep of the events they've
// handled: a step that runs twice sends one.
type Steps struct {
	db *pgxpool.Pool
}

// NewSteps returns notify's steps, for its worker.
func NewSteps(db *pgxpool.Pool) *Steps {
	return &Steps{db: db}
}

// Register puts notify's steps on its worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.Learn: s.Learn, tenancy.Welcome: s.Welcome, tenancy.SetupFailed: s.SetupFailed,
		tenancy.Goodbye: s.Goodbye, tenancy.DisableEndpoints: s.DisableEndpoints,
		tenancy.EnableEndpoints: s.EnableEndpoints, tenancy.EraseNotify: s.Erase,
	})
}

// erasing is every table where notify keeps an organization's rows, children
// first: its webhooks, its notifications, and its own copy of who's who.
var erasing = erasure.Plan{
	Step: tenancy.EraseNotify,
	Tables: []string{
		"webhook_attempts", "webhook_queue", "webhook_deliveries", "webhook_messages",
		"webhook_endpoints", "sends", "inbox", "deliveries", "notifications", "preferences",
		"members", "organizations",
	},
}

// Erase deletes everything notify holds of an organization.
func (s *Steps) Erase(ctx context.Context, org uuid.UUID) (tenancy.Removed, error) {
	return erasure.Delete(ctx, s.db, org, erasing)
}

// Learn keeps a new organization's name and its owner: whatever happens next,
// we'll write to them about it.
func (s *Steps) Learn(ctx context.Context, org tenancy.Org) error {
	return s.as(ctx, org, func(ctx context.Context, tx pgx.Tx) error {
		const save = `INSERT INTO organizations (tenant_id, name) VALUES ($1, $2)
			ON CONFLICT (tenant_id) DO UPDATE SET name = $2, updated_at = now()`
		if _, err := tx.Exec(ctx, save, org.ID, org.Name); err != nil {
			return err
		}
		return saveMember(ctx, tx, org.Owner, org.Email, authz.Owner, nil, time.Now())
	})
}

// Welcome writes the welcome, once.
func (s *Steps) Welcome(ctx context.Context, org tenancy.Org) error {
	return s.once(ctx, org, "welcome", org.ID, Welcome, Org{Org: org.Name})
}

// SetupFailed tells the owner, once, that the setup was undone.
func (s *Steps) SetupFailed(ctx context.Context, org tenancy.Org) error {
	return s.once(ctx, org, "setup-failed", org.ID, SetupFailed, Org{Org: org.Name})
}

// Goodbye tells the owner the organization is closed, and how long it's kept:
// once for each time it closes, which is once for each run of offboarding.
func (s *Steps) Goodbye(ctx context.Context, org tenancy.Org, until time.Time) error {
	run, err := uuid.Parse(activity.GetInfo(ctx).WorkflowExecution.RunID)
	if err != nil {
		return err
	}
	return s.once(ctx, org, "goodbye", run, AccountClosed, Kept{Org: org.Name, Until: until})
}

// whyClosed is what a webhook endpoint that closing turned off says.
const whyClosed = "its organization is closed"

// DisableEndpoints turns off every endpoint that's on. What would have gone
// to one is written down as failed, as for any endpoint that's off.
func (s *Steps) DisableEndpoints(ctx context.Context, org tenancy.Org) error {
	return s.as(ctx, org, func(ctx context.Context, tx pgx.Tx) error {
		const off = `UPDATE webhook_endpoints SET disabled_at = now(), disabled_why = $2, updated_at = now()
			WHERE tenant_id = $1 AND disabled_at IS NULL`
		_, err := tx.Exec(ctx, off, org.ID, whyClosed)
		return err
	})
}

// EnableEndpoints turns back on the endpoints that closing turned off, and
// only those: one somebody turned off on purpose stays off.
func (s *Steps) EnableEndpoints(ctx context.Context, org tenancy.Org) error {
	return s.as(ctx, org, func(ctx context.Context, tx pgx.Tx) error {
		const on = `UPDATE webhook_endpoints SET disabled_at = NULL, disabled_why = NULL, updated_at = now()
			WHERE tenant_id = $1 AND disabled_why = $2`
		_, err := tx.Exec(ctx, on, org.ID, whyClosed)
		return err
	})
}

// once writes a notification the first time a step asks for it, by the step's
// name and a key: a second try finds the record, and writes nothing.
func (s *Steps) once(
	ctx context.Context, org tenancy.Org, step string, key uuid.UUID, kind Kind, data any,
) error {
	return s.as(ctx, org, func(ctx context.Context, tx pgx.Tx) error {
		const record = `INSERT INTO processed_events (consumer, event_id) VALUES ($1, $2)
			ON CONFLICT DO NOTHING`
		tag, err := tx.Exec(ctx, record, "step:"+step, key)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return Notify(ctx, tx, kind, data, time.Now())
	})
}

// as runs fn in a transaction, as the organization.
func (s *Steps) as(ctx context.Context, org tenancy.Org, fn func(context.Context, pgx.Tx) error) error {
	ctx = tenant.With(ctx, org.ID)
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error { return fn(ctx, tx) })
}
