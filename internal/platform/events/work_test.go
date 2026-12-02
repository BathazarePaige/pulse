package events

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// connect returns a Bus on the Compose NATS, or skips the test without one.
func connect(t *testing.T) *Bus {
	t.Helper()
	cfg, _ := config.Load("test", "", func(string) string { return "" })
	bus, err := Connect(cfg.NATSURL, "test", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bus.Close)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := bus.Ping(ctx); err != nil {
		t.Skip("no NATS on localhost:4222, make up starts one")
	}
	return bus
}

// eventually waits up to ten seconds for ok to be true.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited ten seconds for %s", what)
		}
	}
}

// A job that keeps failing is tried five times and parked in DEAD, with its
// reason. Sent back from there, it's done, and DEAD lets it go.
func TestWorkerParksAndReplays(t *testing.T) {
	bus := connect(t)
	waits := retryAfter
	retryAfter = []time.Duration{50 * time.Millisecond} // no test waits 23 seconds
	t.Cleanup(func() { retryAfter = waits })

	job := Event{ID: uuid.NewV7(), Tenant: uuid.NewV7(), Time: time.Now().UTC()}
	job.Type = "jobs.test." + job.ID.String() // a queue of its own
	var tries, wrongTenant atomic.Int32
	var away atomic.Bool
	away.Store(true)
	do := func(ctx context.Context, e Event) error {
		tries.Add(1)
		if org, _ := tenant.From(ctx); org != job.Tenant {
			wrongTenant.Add(1)
		}
		if away.Load() {
			return errors.New("the database is away")
		}
		return nil
	}
	name := "test-" + job.ID.String()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		NewWorker(bus, name, job.Type, 2, do, slog.New(slog.DiscardHandler)).Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = bus.js.DeleteConsumer(context.Background(), jobStream, name)
	})
	if err := bus.publish(t.Context(), job); err != nil {
		t.Fatal(err)
	}

	var parked Parked
	eventually(t, "the job to be parked", func() bool {
		all, err := bus.Parked(t.Context())
		for _, p := range all {
			if p.ID == job.ID {
				parked = p
			}
		}
		return err == nil && parked.ID == job.ID
	})
	if tries.Load() != 5 || parked.Tries != 5 || parked.Subject != job.Type ||
		parked.Reason != "out of tries: the database is away" || parked.Tenant != job.Tenant {
		t.Fatalf("after %d tries, got %+v", tries.Load(), parked)
	}

	away.Store(false)
	if err := bus.Replay(t.Context(), parked.Seq); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the replayed job to be done", func() bool { return tries.Load() == 6 })
	all, err := bus.Parked(t.Context())
	for _, p := range all {
		if p.ID == job.ID {
			t.Fatalf("still parked after it was done: %+v", p)
		}
	}
	if err != nil || wrongTenant.Load() != 0 {
		t.Fatalf("%v, and %d tries without the job's tenant", err, wrongTenant.Load())
	}
}

// Waiting counts the jobs that no worker has taken: not the ones in its hands.
func TestWorkerCountsWaiting(t *testing.T) {
	bus := connect(t)
	id := uuid.NewV7().String()
	subject, name := "jobs.test."+id, "test-"+id
	release := make(chan struct{})
	do := func(ctx context.Context, e Event) error {
		<-release
		return nil
	}
	w := NewWorker(bus, name, subject, 1, do, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()
	t.Cleanup(func() {
		close(release)
		cancel()
		<-done
		_ = bus.js.DeleteConsumer(context.Background(), jobStream, name)
	})
	for range 3 {
		job := Event{ID: uuid.NewV7(), Type: subject, Tenant: uuid.NewV7(), Time: time.Now().UTC()}
		if err := bus.publish(t.Context(), job); err != nil {
			t.Fatal(err)
		}
	}
	// One slot: one job in its hands, and two waiting.
	eventually(t, "two jobs waiting", func() bool {
		n, err := w.Waiting(t.Context())
		return err == nil && n == 2
	})
}
