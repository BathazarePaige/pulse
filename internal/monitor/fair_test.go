package monitor

import (
	"context"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/monitor/probe"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// queueOf is a queue that always has n jobs waiting.
type queueOf int

func (q queueOf) Waiting(context.Context) (int, error) { return int(q), nil }

// overdue gives ctx's tenant n monitors on the schedule, all of them due since
// ago, and returns the tenant. They're deleted when the test ends.
func overdue(t *testing.T, h *Handler, ctx context.Context, n int, ago time.Duration) uuid.UUID {
	t.Helper()
	org, _ := tenant.From(ctx)
	add := `WITH m AS (
			INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds)
			SELECT $1, 'site ' || i, 'https://site.test', 60, 10
			FROM generate_series(1, $2) AS i RETURNING tenant_id, id)
		INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
		SELECT id, tenant_id, interval '1 minute', now() - make_interval(secs => $3) FROM m`
	err := tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, add, org, n, ago.Seconds())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := tenant.With(context.Background(), org)
		_ = tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "DELETE FROM monitors WHERE tenant_id = $1", org)
			return err
		})
	})
	return org
}

// busy counts a tenant's turns in flight: claimed, with no result yet.
func busy(t *testing.T, h *Handler, org uuid.UUID) int {
	t.Helper()
	const out = `SELECT count(*) FROM schedule
		WHERE tenant_id = $1 AND claimed_at > now() - interval '2 minutes'`
	var n int
	if err := h.store.db.QueryRow(t.Context(), out, org).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// One monitor that's due gets its turn in the first claim, next to a tenant
// with two thousand that have waited longer.
func TestClaimIsFair(t *testing.T) {
	h := newHandler(t)
	globex := overdue(t, h, as(t, h), 2000, 5*time.Minute)
	acme := overdue(t, h, as(t, h), 1, time.Second)

	s := NewScheduler(h.store.db, queueOf(0), slog.New(slog.DiscardHandler))
	if _, err := s.Claim(t.Context(), 10); err != nil {
		t.Fatal(err)
	}
	if got := busy(t, h, acme); got != 1 {
		t.Fatalf("acme has %d turns in flight, want its one", got)
	}
	if got := busy(t, h, globex); got == 0 {
		t.Fatal("globex has nothing in flight, and it has two thousand due")
	}
}

// A tenant has no more than inFlight turns out at once. A result gives one
// back, and so do two minutes without one.
func TestClaimCapsATenant(t *testing.T) {
	h := newHandler(t)
	ctx := as(t, h)
	globex := overdue(t, h, ctx, 100, time.Minute)
	s := NewScheduler(h.store.db, queueOf(0), slog.New(slog.DiscardHandler))
	claim := func() {
		if _, err := s.Claim(t.Context(), 50); err != nil {
			t.Fatal(err)
		}
	}

	claim()
	claim()
	if got := busy(t, h, globex); got != inFlight {
		t.Fatalf("%d turns in flight, want %d", got, inFlight)
	}
	// One result comes back, and one more turn may go out.
	var id uuid.UUID
	var turn time.Time
	const one = "SELECT monitor_id, claimed_turn FROM schedule WHERE tenant_id = $1 AND claimed_at IS NOT NULL"
	if err := h.store.db.QueryRow(ctx, one, globex).Scan(&id, &turn); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Record(ctx, id, &turn, probe.Result{StartedAt: time.Now(), Up: true}); err != nil {
		t.Fatal(err)
	}
	if got := busy(t, h, globex); got != inFlight-1 {
		t.Fatalf("after a result, %d in flight, want %d", got, inFlight-1)
	}
	claim()
	if got := busy(t, h, globex); got != inFlight {
		t.Fatalf("%d turns in flight, want %d", got, inFlight)
	}
	// Results that never come: after two minutes, those turns stop counting.
	const lost = "UPDATE schedule SET claimed_at = now() - interval '3 minutes' WHERE tenant_id = $1"
	if _, err := h.store.db.Exec(ctx, lost, globex); err != nil {
		t.Fatal(err)
	}
	claim()
	if got := busy(t, h, globex); got != inFlight {
		t.Fatalf("after the lost turns, %d in flight, want %d new ones", got, inFlight)
	}
}

// A queue that's full gets nothing more, and one with room gets what fits.
func TestSchedulerKeepsTheQueueShort(t *testing.T) {
	h := newHandler(t)
	acme := overdue(t, h, as(t, h), 20, time.Minute)

	full := NewScheduler(h.store.db, queueOf(queueAhead), slog.New(slog.DiscardHandler))
	if n, err := full.next(t.Context()); n != 0 || err != nil || busy(t, h, acme) != 0 {
		t.Fatalf("a full queue got %d more jobs, %v", n, err)
	}
	room := NewScheduler(h.store.db, queueOf(queueAhead-5), slog.New(slog.DiscardHandler))
	if n, err := room.next(t.Context()); n != 5 || err != nil {
		t.Fatalf("a queue with room for 5 got %d, %v", n, err)
	}
}
