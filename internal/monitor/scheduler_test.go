package monitor

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// placeOf returns a monitor's row on the schedule, and false when it has none.
func placeOf(t *testing.T, h *Handler, id uuid.UUID) (every time.Duration, due time.Time, ok bool) {
	t.Helper()
	const place = "SELECT extract(epoch FROM every)::int, due_at FROM schedule WHERE monitor_id = $1"
	var secs int
	err := h.store.db.QueryRow(t.Context(), place, id).Scan(&secs, &due)
	if err == pgx.ErrNoRows {
		return 0, due, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return time.Duration(secs) * time.Second, due, true
}

// The schedule changes in the same transaction as the monitor: created, changed,
// paused, resumed and deleted.
func TestScheduleKeepsInStep(t *testing.T) {
	h := newHandler(t)
	acme := as(t, h)
	shop, _ := valid(Settings{Name: "Acme's shop", URL: "https://shop.acme.test"})
	before := time.Now()
	m, err := h.store.Create(acme, shop)
	if err != nil {
		t.Fatal(err)
	}
	// First due somewhere in its first minute: a thousand new monitors don't
	// all come due in the same second.
	every, due, ok := placeOf(t, h, m.ID)
	if !ok || every != time.Minute || due.Before(before) || due.After(before.Add(time.Minute+time.Second)) {
		t.Fatalf("created: got %v, %v, %v, want due within its first minute", every, due, ok)
	}

	shop.Interval = 5 * time.Minute
	if _, err := h.store.Update(acme, m.ID, shop); err != nil {
		t.Fatal(err)
	}
	if every, _, _ := placeOf(t, h, m.ID); every != 5*time.Minute {
		t.Fatalf("updated: every %v, want 5m", every)
	}
	if _, err := h.store.SetPaused(acme, m.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := placeOf(t, h, m.ID); ok {
		t.Fatal("paused, and still on the schedule")
	}
	// A paused monitor that's changed stays off it.
	if _, err := h.store.Update(acme, m.ID, shop); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := placeOf(t, h, m.ID); ok {
		t.Fatal("paused and changed, and back on the schedule")
	}
	if _, err := h.store.SetPaused(acme, m.ID, false); err != nil {
		t.Fatal(err)
	}
	if every, _, ok := placeOf(t, h, m.ID); !ok || every != 5*time.Minute {
		t.Fatalf("resumed: got %v, %v", every, ok)
	}
	if err := h.store.Delete(acme, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := placeOf(t, h, m.ID); ok {
		t.Fatal("deleted, and still on the schedule")
	}
}

// Two schedulers claim at the same time. Every due monitor is claimed once,
// moves on to a turn in the future, and gets exactly one job.
func TestClaimSharesTheWork(t *testing.T) {
	h := newHandler(t)
	acme := as(t, h)
	org, _ := tenant.From(acme)
	const monitors = 200
	// Two hundred monitors, every one of them due, and for a while now.
	err := tenant.InTx(acme, h.store.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(acme, `WITH m AS (
				INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds)
				SELECT $1, 'shop ' || i, 'https://shop.acme.test', 60, 10
				FROM generate_series(1, $2) AS i RETURNING tenant_id, id)
			INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
			SELECT id, tenant_id, interval '1 minute', now() - interval '90 seconds' FROM m`, org, monitors)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 2 {
		s := NewScheduler(h.store.db, slog.New(slog.DiscardHandler))
		wg.Go(func() {
			for {
				n, err := s.Claim(context.Background(), 7)
				if err != nil {
					t.Error(err)
				}
				if n == 0 || err != nil {
					return
				}
			}
		})
	}
	wg.Wait()

	const jobs = "SELECT payload FROM outbox WHERE tenant_id = $1 AND type = $2"
	rows, _ := h.store.db.Query(t.Context(), jobs, org, events.CheckJob)
	payloads, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range payloads {
		var job monitorv1.CheckJob
		if err := proto.Unmarshal(p, &job); err != nil {
			t.Fatal(err)
		}
		if seen[job.GetMonitorId()] {
			t.Fatalf("monitor %s was claimed twice", job.GetMonitorId())
		}
		seen[job.GetMonitorId()] = true
	}
	if len(seen) != monitors {
		t.Fatalf("got %d jobs, want %d", len(seen), monitors)
	}
	// Ninety seconds late, with a turn every minute: the next turn is the one
	// after now, and the turn we missed in between isn't owed to anybody.
	const next = `SELECT count(*) FROM schedule
		WHERE tenant_id = $1 AND due_at > now() AND due_at <= now() + interval '1 minute'`
	var moved int
	if err := h.store.db.QueryRow(t.Context(), next, org).Scan(&moved); err != nil || moved != monitors {
		t.Fatalf("%d of %d moved on to their next turn, %v", moved, monitors, err)
	}
}
