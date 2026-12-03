package metering

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/platform/erasure"
	"github.com/dev-marker/pulse/internal/platform/export"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Steps is metering's part of a tenant's life: so far, only its end.
type Steps struct {
	db    *pgxpool.Pool
	store *Store
	files files.Store
}

// NewSteps returns metering's steps, for its worker. Its part of a copy goes into files.
func NewSteps(db *pgxpool.Pool, store *Store, files files.Store) *Steps {
	return &Steps{db: db, store: store, files: files}
}

// Register puts metering's steps on its worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.EraseMetering: s.Erase, tenancy.ExportMetering: s.Export,
	})
}

// erasing is what metering keeps of an organization in Postgres. Its usage
// is in ClickHouse, in the tables of Analytics.
var erasing = erasure.Plan{
	Step:   tenancy.EraseMetering,
	Tables: []string{"periods", "allowances"},
}

// Analytics is every ClickHouse table that holds an organization's rows.
var Analytics = []string{"usage_events", "usage_hourly"}

// exporting is what metering puts in an organization's copy from Postgres:
// its billing periods. Its usage, from ClickHouse, goes in beside them, an
// hour at a time.
var exporting = export.Plan{
	Step:   tenancy.ExportMetering,
	Tables: []export.Table{{Name: "periods"}},
	Left: map[string]string{
		"allowances":   "our copy of the plan: it's in entitlements' part",
		"usage_events": "one row for every check and email: they're in monitor's and notify's parts",
	},
}

// Exported is every ClickHouse table in the copy.
var Exported = []string{"usage_hourly"}

// Export writes metering's part of a copy: its periods, and its usage, an hour at a time.
func (s *Steps) Export(ctx context.Context, x tenancy.Export) (tenancy.Part, error) {
	p, err := export.Write(ctx, s.db, s.files, x.Dir+"/metering", x.Org, exporting)
	if err != nil {
		return p, err
	}
	name := x.Dir + "/metering/usage_hourly.001.jsonl.gz"
	f, err := export.Lines(ctx, s.files, name, func(emit func([]byte) error) error {
		return s.store.Hourly(tenant.With(ctx, x.Org), emit)
	})
	p.Files = append(p.Files, f)
	return p, err
}

// Erase deletes an organization's periods, and every usage event it had.
func (s *Steps) Erase(ctx context.Context, org uuid.UUID) (tenancy.Removed, error) {
	r, err := erasure.Delete(ctx, s.db, org, erasing)
	if err != nil {
		return r, err
	}
	for _, table := range Analytics {
		n, err := s.store.Erase(ctx, table, org)
		if err != nil {
			return r, err
		}
		r.Rows[table] = n
	}
	r.At = time.Now()
	return r, nil
}

// Erase deletes an organization's rows from one table, and says how many
// there were. It goes through query and exec, like any read, so the row
// policy sees the organization.
func (s *Store) Erase(ctx context.Context, table string, org uuid.UUID) (int64, error) {
	ctx = tenant.With(ctx, org)
	rows, err := s.query(ctx, "SELECT count() FROM "+table+" WHERE tenant_id = ?", org)
	if err != nil {
		return 0, err
	}
	var n uint64
	for rows.Next() {
		err = rows.Scan(&n)
	}
	if err := errors.Join(err, rows.Err(), rows.Close()); err != nil || n == 0 {
		return 0, err
	}
	return int64(n), s.exec(ctx, "DELETE FROM "+table+" WHERE tenant_id = ?", org)
}
