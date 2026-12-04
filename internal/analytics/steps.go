package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"uuid"

	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/platform/export"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Steps is analytics' part of a tenant's life: its copy, its end, and its
// weekly report.
type Steps struct {
	store *Store
	files files.Store
	links Links
}

// NewSteps returns analytics' steps, for its worker. Its part of a copy goes
// into files, and so does a week's report, behind a link made with links.
func NewSteps(store *Store, files files.Store, links Links) *Steps {
	return &Steps{store: store, files: files, links: links}
}

// Register puts analytics' steps and workflows on its worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.EraseAnalytics: s.Erase, tenancy.ExportAnalytics: s.Export,
		tenancy.WriteWeek: s.WriteWeek, tenancy.CountWeek: s.CountWeek,
	})
	w.RegisterWorkflow(Weekly)
	w.RegisterWorkflow(Week)
	w.RegisterWorkflow(Founders)
}

// Tables is every ClickHouse table that holds an organization's rows.
var Tables = []string{"check_results", "checks_hourly", "checks_daily"}

// Kept is a table with a tenant that erasing leaves alone, on purpose: Pulse's
// own record of what each customer paid a month. It holds no person and none
// of the customer's data, and deleting it would rewrite every month it's in.
var Kept = []string{"subscription_changes"}

// Export writes analytics' part of a copy: every check it keeps, the last
// thirteen months. The last week is in monitor's part too, as monitor has it.
func (s *Steps) Export(ctx context.Context, x tenancy.Export) (tenancy.Part, error) {
	name := x.Dir + "/analytics/check_results.001.jsonl.gz"
	f, err := export.Lines(ctx, s.files, name, func(emit func([]byte) error) error {
		return s.store.Checks(tenant.With(ctx, x.Org), emit)
	})
	return tenancy.Part{
		Step: tenancy.ExportAnalytics.Name, Files: []tenancy.File{f},
		Left: map[string]string{"checks_hourly": "rollups: sums of the checks that are in the copy",
			"checks_daily": "rollups: sums of the checks that are in the copy"},
	}, err
}

// Erase deletes every check an organization had, and its rollups.
func (s *Steps) Erase(ctx context.Context, org uuid.UUID) (tenancy.Removed, error) {
	r := tenancy.Removed{Step: tenancy.EraseAnalytics.Name, Rows: map[string]int64{}}
	for _, table := range Tables {
		n, err := s.store.Erase(ctx, table, org)
		if err != nil {
			return r, err
		}
		r.Rows[table] = n
	}
	r.At = time.Now()
	return r, nil
}

// Checks emits every check of the calling organization as a line of JSON,
// oldest first.
func (s *Store) Checks(ctx context.Context, emit func([]byte) error) error {
	rows, err := s.query(ctx, `SELECT toString(id), toString(monitor_id), started_at, up, status_code,
		error, total_us FROM check_results ORDER BY monitor_id, started_at`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c struct {
			ID        string    `json:"id"`
			Monitor   string    `json:"monitor_id"`
			StartedAt time.Time `json:"started_at"`
			Up        bool      `json:"up"`
			Status    uint16    `json:"status_code"`
			Error     string    `json:"error,omitempty"`
			TotalUs   uint32    `json:"total_us"`
		}
		err := rows.Scan(&c.ID, &c.Monitor, &c.StartedAt, &c.Up, &c.Status, &c.Error, &c.TotalUs)
		if err != nil {
			return err
		}
		line, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if err := emit(line); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Erase deletes an organization's rows from one table, and says how many
// there were. It goes through query, like any read, so the row policy sees
// the organization.
func (s *Store) Erase(ctx context.Context, table string, org uuid.UUID) (int64, error) {
	ctx = tenant.With(ctx, org)
	rows, err := s.query(ctx, "SELECT count() FROM "+table)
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
