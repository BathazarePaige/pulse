package monitor

import (
	"context"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/monitor/db"
	"github.com/dev-marker/pulse/internal/platform/erasure"
	"github.com/dev-marker/pulse/internal/platform/export"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Steps is monitor's part of a tenant's life: the schedule. Taking monitors
// off it, or putting them back, twice, leaves it as once does.
type Steps struct {
	store *Store
	files files.Store
}

// NewSteps returns monitor's steps, for its worker. Its part of a copy goes into files.
func NewSteps(store *Store, files files.Store) *Steps {
	return &Steps{store: store, files: files}
}

// Register puts monitor's steps on its worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.StopMonitors: s.StopMonitors, tenancy.StartMonitors: s.StartMonitors,
		tenancy.EraseMonitor: s.Erase, tenancy.ExportMonitor: s.Export,
		tenancy.MonitorNames: s.Names,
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

// exporting is what monitor puts in an organization's copy: every monitor,
// and every check it ever made. What it leaves out is ours, not theirs.
var exporting = export.Plan{
	Step: tenancy.ExportMonitor,
	Tables: []export.Table{
		{Name: "monitors", Key: "id"},
		{Name: "check_results", Key: "id"},
	},
	Left: map[string]string{
		"schedule":         "when we check each monitor next: our own queue",
		"idempotency_keys": "a day's record of requests we already answered",
		"standings":        "our copy of billing's news: it's in billing's part",
		"allowances":       "our copy of the plan: it's in entitlements' part",
	},
}

// Export writes the organization's monitors and checks into the file store,
// and hands back only where they are.
func (s *Steps) Export(ctx context.Context, x tenancy.Export) (tenancy.Part, error) {
	return export.Write(ctx, s.store.db, s.files, x.Dir+"/monitor", x.Org, exporting)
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

// Names is every monitor of an organization, by its ID: what a report calls them.
func (s *Steps) Names(ctx context.Context, org uuid.UUID) (map[string]string, error) {
	names := map[string]string{}
	err := tenant.InTx(tenant.With(ctx, org), s.store.db, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, "SELECT id::text, name FROM monitors")
		var id, name string
		_, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error {
			names[id] = name
			return nil
		})
		return err
	})
	return names, err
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
