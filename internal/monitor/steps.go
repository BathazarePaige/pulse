package monitor

import (
	"context"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/monitor/db"
	"github.com/dev-marker/pulse/internal/platform/erasure"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Steps is monitor's part of a tenant's life: the schedule. Taking monitors
// off it, or putting them back, twice, leaves it as once does.
type Steps struct {
	store *Store
}

// NewSteps returns monitor's steps, for its worker.
func NewSteps(store *Store) *Steps {
	return &Steps{store: store}
}

// Register puts monitor's steps on its worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.StopMonitors: s.StopMonitors, tenancy.StartMonitors: s.StartMonitors,
		tenancy.EraseMonitor: s.Erase,
	})
}

// erasing is every table where monitor keeps an organization's rows,
// children first, so every delete is a small batch and no cascade is big.
var erasing = erasure.Plan{
	Step: tenancy.EraseMonitor,
	Tables: []string{
		"check_results", "schedule", "idempotency_keys", "monitors", "standings", "allowances",
	},
}

// Erase deletes an organization's monitors, and every check they ever made.
func (s *Steps) Erase(ctx context.Context, org uuid.UUID) (tenancy.Removed, error) {
	return erasure.Delete(ctx, s.store.db, org, erasing)
}

// StopMonitors takes a closing organization's monitors off the schedule. The
// monitors stay, with their settings and their history, while it's kept.
func (s *Steps) StopMonitors(ctx context.Context, org tenancy.Org) error {
	return tenant.InTx(tenant.With(ctx, org.ID), s.store.db, func(tx pgx.Tx) error {
		q := s.store.q.WithTx(tx)
		if err := q.SetClosed(ctx, db.SetClosedParams{TenantID: org.ID, Closed: true}); err != nil {
			return err
		}
		return q.UnscheduleAll(ctx, org.ID)
	})
}

// StartMonitors puts them back, for an organization that was brought back,
// unless billing has it suspended.
func (s *Steps) StartMonitors(ctx context.Context, org tenancy.Org) error {
	return tenant.InTx(tenant.With(ctx, org.ID), s.store.db, func(tx pgx.Tx) error {
		q := s.store.q.WithTx(tx)
		if err := q.SetClosed(ctx, db.SetClosedParams{TenantID: org.ID, Closed: false}); err != nil {
			return err
		}
		return q.ScheduleAll(ctx, org.ID)
	})
}
