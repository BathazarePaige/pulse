package entitlements

import (
	"context"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/entitlements/db"
	"github.com/dev-marker/pulse/internal/platform/erasure"
	"github.com/dev-marker/pulse/internal/platform/export"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Steps is entitlements' part of a tenant's life: what its plan allows, from
// the first second it exists, not from whenever billing's event arrives.
type Steps struct {
	store *Store
	files files.Store
}

// NewSteps returns entitlements' steps, for its worker. Its part of a copy goes into files.
func NewSteps(store *Store, files files.Store) *Steps {
	return &Steps{store: store, files: files}
}

// Register puts entitlements' steps on its worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.Grant: s.Grant, tenancy.Revoke: s.Revoke, tenancy.EraseEntitlements: s.Erase,
		tenancy.ExportEntitlements: s.Export,
	})
}

// erasing is what entitlements keeps of an organization: its copy of the
// subscription, and the overrides staff gave it.
var erasing = erasure.Plan{
	Step:   tenancy.EraseEntitlements,
	Tables: []string{"overrides", "subscriptions"},
}

// Erase deletes what entitlements holds of an organization.
func (s *Steps) Erase(ctx context.Context, org uuid.UUID) (tenancy.Removed, error) {
	return erasure.Delete(ctx, s.store.db, org, erasing)
}

// exporting is what entitlements puts in an organization's copy: its plan,
// as we know it, and every value staff gave it on top.
var exporting = export.Plan{
	Step: tenancy.ExportEntitlements,
	Tables: []export.Table{
		{Name: "subscriptions", Key: "id"},
		{Name: "overrides", Key: "id"},
	},
}

// Export writes entitlements' part of a copy.
func (s *Steps) Export(ctx context.Context, x tenancy.Export) (tenancy.Part, error) {
	return export.Write(ctx, s.store.db, s.files, x.Dir+"/entitlements", x.Org, exporting)
}

// Grant makes the organization resolve to the plan billing just started. Our
// copy of its subscription is the same one billing's events keep, and the
// newest word wins, so the event that follows, or this step twice, changes nothing.
func (s *Steps) Grant(ctx context.Context, org tenancy.Org, sub tenancy.Subscription) error {
	return s.store.save(ctx, org, sub.Plan, sub.Status)
}

// Revoke takes it back: without a live subscription, the organization
// resolves to the plan called none, which allows nothing.
func (s *Steps) Revoke(ctx context.Context, org tenancy.Org) error {
	return s.store.save(ctx, org, "none", "canceled")
}

// save keeps a plan and a status for org, as of now, and tells every service.
func (s *Store) save(ctx context.Context, org tenancy.Org, plan, status string) error {
	ctx = tenant.With(ctx, org.ID)
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		n, err := q.SaveSubscription(ctx, db.SaveSubscriptionParams{
			TenantID: org.ID, PlanID: plan, Status: status, ChangedAt: time.Now(),
		})
		if err != nil || n == 0 {
			return err
		}
		_, err = announce(ctx, q, tx, org.ID)
		return err
	})
}
