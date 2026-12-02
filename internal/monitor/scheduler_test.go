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
	m, err := h.store.Create(acme, shop, plenty)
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

// Two schedulers claim at the same time, for twenty tenants. Every due monitor
// is claimed once, moves on to a turn in the future, and gets exactly one job.
func TestClaimSharesTheWork(t *testing.T) {
	h := newHandler(t)
	var orgs []uuid.UUID
	for range 20 {
		orgs = append(orgs, overdue(t, h, as(t, h), 10, 90*time.Second))
	}

	var wg sync.WaitGroup
	for range 2 {
		s := NewScheduler(h.store.db, queueOf(0), slog.New(slog.DiscardHandler))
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

	const jobs = "SELECT payload FROM outbox WHERE tenant_id = ANY($1) AND type = $2"
	rows, _ := h.store.db.Query(t.Context(), jobs, orgs, events.CheckJob)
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
	if len(seen) != 200 {
		t.Fatalf("got %d jobs, want 200", len(seen))
	}
	// Ninety seconds late, with a turn every minute: the next turn is the one
	// after now, and the turn we missed in between isn't owed to anybody.
	const next = `SELECT count(*) FROM schedule
		WHERE tenant_id = ANY($1) AND due_at > now() AND due_at <= now() + interval '1 minute'`
	var moved int
	if err := h.store.db.QueryRow(t.Context(), next, orgs).Scan(&moved); err != nil || moved != 200 {
		t.Fatalf("%d of 200 moved on to their next turn, %v", moved, err)
	}
}
