package events

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"
)

// batches runs a batcher on a subject of its own until the test ends, and
// returns the subject. flush is handed every batch, as it was handed.
func batches(t *testing.T, bus *Bus, size int, wait time.Duration, flush Flush) string {
	t.Helper()
	subject := "pulse.test." + uuid.NewV7().String()
	name := "test-" + uuid.NewV7().String()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		NewBatcher(bus, name, subject, size, wait, flush, slog.New(slog.DiscardHandler)).Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = bus.js.DeleteConsumer(context.Background(), streamName, name)
	})
	return subject
}

// send publishes n events on subject.
func send(t *testing.T, bus *Bus, subject string, n int) {
	t.Helper()
	for range n {
		e := Event{ID: uuid.NewV7(), Type: subject, Tenant: uuid.NewV7(), Time: time.Now().UTC()}
		if err := bus.publish(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
}

// A batch is handed on when it's full, and what's left when the wait runs out.
func TestBatcherFlushesOnSizeAndTime(t *testing.T) {
	bus := connect(t)
	var mu sync.Mutex
	var sizes []int
	subject := batches(t, bus, 10, 300*time.Millisecond, func(_ context.Context, batch []Event) error {
		mu.Lock()
		defer mu.Unlock()
		sizes = append(sizes, len(batch))
		return nil
	})
	send(t, bus, subject, 25)
	eventually(t, "25 events", func() bool {
		mu.Lock()
		defer mu.Unlock()
		total := 0
		for _, n := range sizes {
			total += n
		}
		return total == 25
	})
	if !slices.Equal(sizes, []int{10, 10, 5}) {
		t.Fatalf("batches of %v, want two full ones, and five when the wait ran out", sizes)
	}
}

// A batch whose flush fails is acked not at all, and comes back whole: the
// same events, until a flush takes them.
func TestBatcherAcksOnlyAfterFlush(t *testing.T) {
	bus := connect(t)
	waits := retryAfter
	retryAfter = []time.Duration{50 * time.Millisecond}
	t.Cleanup(func() { retryAfter = waits })

	var mu sync.Mutex
	var tries [][]uuid.UUID
	subject := batches(t, bus, 100, 300*time.Millisecond, func(_ context.Context, batch []Event) error {
		mu.Lock()
		defer mu.Unlock()
		var ids []uuid.UUID
		for _, e := range batch {
			ids = append(ids, e.ID)
		}
		tries = append(tries, ids)
		if len(tries) == 1 {
			return errors.New("the store is away")
		}
		return nil
	})
	send(t, bus, subject, 5)
	eventually(t, "a second try", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(tries) >= 2
	})
	time.Sleep(time.Second) // nothing more may come: the second try was acked
	mu.Lock()
	defer mu.Unlock()
	if len(tries) != 2 || len(tries[0]) != 5 || !sameIDs(tries[0], tries[1]) {
		t.Fatalf("tries %v, want the same five events twice, and nothing after", tries)
	}
}

func sameIDs(a, b []uuid.UUID) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.SortFunc(a, uuid.UUID.Compare)
	slices.SortFunc(b, uuid.UUID.Compare)
	return slices.Equal(a, b)
}
