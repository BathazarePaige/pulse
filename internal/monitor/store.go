package monitor

import (
	"cmp"
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/monitor/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/idempotency"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Store keeps monitors and their checks in monitor's own database.
type Store struct {
	db *pgxpool.Pool
	q  *db.Queries
}

// NewStore returns a store that runs its queries on pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{db: pool, q: db.New(pool)}
}

// inTenant runs fn in a transaction for the tenant in ctx, with our queries bound to it.
func (s *Store) inTenant(ctx context.Context, fn func(q *db.Queries, org uuid.UUID) error) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		return fn(s.q.WithTx(tx), org)
	})
}

// one runs a query that returns a single monitor of the tenant in ctx. No row
// is ErrNotFound: that's the answer for a monitor of somebody else's, too.
func (s *Store) one(
	ctx context.Context, query func(tx pgx.Tx, q *db.Queries, org uuid.UUID) (db.Monitor, error),
) (Monitor, error) {
	var m Monitor
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		row, err := query(tx, s.q.WithTx(tx), org)
		m = fromRow(row)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Monitor{}, ErrNotFound
	}
	return m, err
}

// Create stores a new monitor for the tenant in ctx, unless it has most of
// them already: that's ErrLimit. Creates for one tenant take turns, so two at
// once can't both see room for one more.
func (s *Store) Create(ctx context.Context, set Settings, most int64) (Monitor, error) {
	m, _, err := s.CreateOnce(ctx, set, most, idempotency.Request{})
	return m, err
}

// CreateOnce is Create for a request that may come again. A key we've seen
// creates nothing, and gets the monitor the first request made: replayed.
func (s *Store) CreateOnce(
	ctx context.Context, set Settings, most int64, req idempotency.Request,
) (m Monitor, replayed bool, err error) {
	err = tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		m, replayed, err = idempotency.Once(ctx, tx, req, func() (Monitor, error) {
			if err := q.LockMonitors(ctx, org); err != nil {
				return Monitor{}, err
			}
			n, err := q.CountMonitors(ctx, org)
			if err != nil || n >= most {
				return Monitor{}, cmp.Or(err, ErrLimit)
			}
			row, err := q.CreateMonitor(ctx, db.CreateMonitorParams{
				TenantID: org, Name: set.Name, Url: set.URL, IntervalSeconds: seconds(set.Interval),
				TimeoutSeconds: seconds(set.Timeout), ExpectedStatus: int32(set.ExpectedStatus),
			})
			if err != nil {
				return Monitor{}, err
			}
			if err := schedule(ctx, q, row); err != nil {
				return Monitor{}, err
			}
			return fromRow(row), audit.Record(ctx, tx, events.MonitorAudit, "monitor.created", target(row),
				audit.Changed("url", "", row.Url))
		})
		return err
	})
	return m, replayed, err
}

// Monitor returns one monitor of the tenant in ctx, or ErrNotFound.
func (s *Store) Monitor(ctx context.Context, id uuid.UUID) (Monitor, error) {
	return s.one(ctx, func(_ pgx.Tx, q *db.Queries, org uuid.UUID) (db.Monitor, error) {
		return q.GetMonitor(ctx, db.GetMonitorParams{TenantID: org, ID: id})
	})
}

// List returns a page of the monitors of the tenant in ctx, oldest first: at
// most n of them, the ones after the monitor with the ID last.
func (s *Store) List(ctx context.Context, last uuid.UUID, n int) ([]Monitor, error) {
	var monitors []Monitor
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) error {
		rows, err := q.ListMonitors(ctx, db.ListMonitorsParams{TenantID: org, After: last, Limit: int32(n)})
		for _, row := range rows {
			monitors = append(monitors, fromRow(row))
		}
		return err
	})
	return monitors, err
}

// Update replaces a monitor's settings, or returns ErrNotFound.
func (s *Store) Update(ctx context.Context, id uuid.UUID, set Settings) (Monitor, error) {
	return s.Change(ctx, id, func(Settings) (Settings, error) { return set, nil })
}

// Change locks a monitor, hands its settings to change, and stores what change
// returns. Two changes to one monitor take turns, so neither undoes the other.
func (s *Store) Change(
	ctx context.Context, id uuid.UUID, change func(Settings) (Settings, error),
) (Monitor, error) {
	return s.one(ctx, func(tx pgx.Tx, q *db.Queries, org uuid.UUID) (db.Monitor, error) {
		row, err := q.LockMonitor(ctx, db.LockMonitorParams{TenantID: org, ID: id})
		if err != nil {
			return row, err
		}
		before := fromRow(row).Settings
		set, err := change(before)
		if err != nil {
			return row, err
		}
		row, err = q.UpdateMonitor(ctx, db.UpdateMonitorParams{
			TenantID: org, ID: id, Name: set.Name, Url: set.URL, IntervalSeconds: seconds(set.Interval),
			TimeoutSeconds: seconds(set.Timeout), ExpectedStatus: int32(set.ExpectedStatus),
		})
		if err != nil {
			return row, err
		}
		if err := schedule(ctx, q, row); err != nil {
			return row, err
		}
		changes := changed(before, set)
		return row, audit.Record(ctx, tx, events.MonitorAudit, "monitor.changed", target(row), changes...)
	})
}

// SetPaused takes a monitor off the schedule, or puts it back.
func (s *Store) SetPaused(ctx context.Context, id uuid.UUID, paused bool) (Monitor, error) {
	return s.one(ctx, func(tx pgx.Tx, q *db.Queries, org uuid.UUID) (db.Monitor, error) {
		row, err := q.SetMonitorPaused(ctx, db.SetMonitorPausedParams{TenantID: org, ID: id, Paused: paused})
		if err != nil {
			return row, err
		}
		if err := schedule(ctx, q, row); err != nil {
			return row, err
		}
		action := "monitor.resumed"
		if paused {
			action = "monitor.paused"
		}
		return row, audit.Record(ctx, tx, events.MonitorAudit, action, target(row))
	})
}

// Delete removes a monitor and its checks, or returns ErrNotFound. The trail
// names the monitor it was, because after this nothing else will.
func (s *Store) Delete(ctx context.Context, id uuid.UUID) error {
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		row, err := q.LockMonitor(ctx, db.LockMonitorParams{TenantID: org, ID: id})
		if err != nil {
			return err
		}
		_, err = q.DeleteMonitor(ctx, db.DeleteMonitorParams{TenantID: org, ID: id})
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, events.MonitorAudit, "monitor.deleted", target(row),
			audit.Changed("url", row.Url, ""))
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// target is a monitor as the trail names it: its ID, and its name right now.
func target(m db.Monitor) audit.Target {
	return audit.Target{Kind: "monitor", ID: m.ID.String(), Name: m.Name}
}

// changed is every setting that's different after a change, before and after.
func changed(before, after Settings) []audit.Change {
	var diff []audit.Change
	add := func(field string, was, is any) {
		if was != is {
			diff = append(diff, audit.Changed(field, was, is))
		}
	}
	add("name", before.Name, after.Name)
	add("url", before.URL, after.URL)
	add("interval", before.Interval, after.Interval)
	add("timeout", before.Timeout, after.Timeout)
	add("expected_status", before.ExpectedStatus, after.ExpectedStatus)
	return diff
}

// schedule keeps a monitor's place on the schedule in step with the monitor,
// inside the transaction that changed it. A paused monitor has no place, and
// any other has one, with its interval. A deleted one loses its place with it.
func schedule(ctx context.Context, q *db.Queries, m db.Monitor) error {
	if m.Paused {
		return q.Unschedule(ctx, db.UnscheduleParams{TenantID: m.TenantID, MonitorID: m.ID})
	}
	return q.Schedule(ctx, db.ScheduleParams{
		MonitorID: m.ID, TenantID: m.TenantID, IntervalSeconds: m.IntervalSeconds,
	})
}

func fromRow(row db.Monitor) Monitor {
	return Monitor{
		ID: row.ID,
		Settings: Settings{
			Name: row.Name, URL: row.Url,
			Interval: time.Duration(row.IntervalSeconds) * time.Second,
			Timeout:  time.Duration(row.TimeoutSeconds) * time.Second, ExpectedStatus: int(row.ExpectedStatus),
		},
		Paused: row.Paused, Status: row.Status, CheckedAt: row.CheckedAt, CreatedAt: row.CreatedAt,
	}
}

func seconds(d time.Duration) int32 {
	return int32(d / time.Second)
}
