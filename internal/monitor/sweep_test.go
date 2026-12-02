package monitor

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"uuid"
)

// Rows that went out long ago are deleted, more than a batch of them. Rows that
// went out a moment ago stay, and so do rows that haven't gone out yet.
func TestSweepClearsTheOutbox(t *testing.T) {
	h := newHandler(t)
	org := uuid.NewV7()
	const add = `INSERT INTO outbox (tenant_id, type, payload, created_at, published_at)
		SELECT $1, 'test', '\x00', now() - make_interval(secs => $2), now() - make_interval(secs => $3)
		FROM generate_series(1, $4)`
	for _, rows := range []struct{ age, sent, n int }{{3600, 3600, 2500}, {60, 60, 10}} {
		if _, err := h.store.db.Exec(t.Context(), add, org, rows.age, rows.sent, rows.n); err != nil {
			t.Fatal(err)
		}
	}
	const waiting = `INSERT INTO outbox (tenant_id, type, payload, created_at)
		SELECT $1, 'test', '\x00', now() - interval '1 hour' FROM generate_series(1, 5)`
	if _, err := h.store.db.Exec(t.Context(), waiting, org); err != nil {
		t.Fatal(err)
	}
	// What a test adds never reaches a relay.
	t.Cleanup(func() {
		const sent = "UPDATE outbox SET published_at = now() WHERE tenant_id = $1"
		_, _ = h.store.db.Exec(context.Background(), sent, org)
	})

	n, err := NewSweeper(h.store.db, slog.New(slog.DiscardHandler)).Sweep(t.Context())
	if err != nil || n < 2500 {
		t.Fatalf("swept %d, %v, want at least 2500", n, err)
	}
	var left, sent int
	const ours = "SELECT count(*), count(published_at) FROM outbox WHERE tenant_id = $1"
	if err := h.store.db.QueryRow(t.Context(), ours, org).Scan(&left, &sent); err != nil {
		t.Fatal(err)
	}
	if left != 15 || sent != 10 {
		t.Fatalf("%d rows left, %d of them sent, want 15 and 10", left, sent)
	}
}

// Two copies ask for the sweep chore at once, and only one of them gets it.
func TestOneSweeperAtATime(t *testing.T) {
	h := newHandler(t)
	const due = "UPDATE chores SET due_at = now() WHERE name = 'sweep'"
	if _, err := h.store.db.Exec(t.Context(), due); err != nil {
		t.Fatal(err)
	}
	var mine atomic.Int32
	var wg sync.WaitGroup
	for range 2 {
		s := NewSweeper(h.store.db, slog.New(slog.DiscardHandler))
		wg.Go(func() {
			ok, err := s.claim(t.Context())
			if err != nil {
				t.Error(err)
			}
			if ok {
				mine.Add(1)
			}
		})
	}
	wg.Wait()
	if mine.Load() != 1 {
		t.Fatalf("%d sweepers claimed the chore, want exactly 1", mine.Load())
	}
}
