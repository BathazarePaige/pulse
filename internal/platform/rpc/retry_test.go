package rpc

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
)

// flaky is a server that's too busy for its first n calls. It counts them all.
func flaky(t *testing.T, n int32) (string, *atomic.Int32) {
	calls := new(atomic.Int32)
	url, _ := serve(t, func(ctx context.Context) error {
		if calls.Add(1) <= n {
			return connect.NewError(connect.CodeUnavailable, errors.New("busy"))
		}
		return nil
	})
	return url, calls
}

// testRetries never really waits: it notes how long it would have.
func testRetries(b *budget, waits *[]time.Duration) retries {
	return retries{budget: b, random: func() float64 { return 0.999 },
		sleep: func(_ context.Context, d time.Duration) error {
			*waits = append(*waits, d)
			return nil
		}}
}

// client calls url through r. A safe client's calls have no side effects.
func client(url string, r retries, safe bool) identityv1connect.OrganizationServiceClient {
	opts := []connect.ClientOption{connect.WithInterceptors(bearer(), r)}
	if safe {
		opts = append(opts, connect.WithIdempotency(connect.IdempotencyNoSideEffects))
	}
	return identityv1connect.NewOrganizationServiceClient(httpClient, url, opts...)
}

// A call that's safe to repeat is tried again, and gets through. One that
// isn't is sent once, whatever happens.
func TestRetrySafe(t *testing.T) {
	var waits []time.Duration
	url, calls := flaky(t, 2)
	safe := client(url, testRetries(newBudget(), &waits), true)
	if _, err := safe.GetOrganization(signed(t), &identityv1.GetOrganizationRequest{}); err != nil {
		t.Fatalf("got %v, want the third try to work", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("%d calls, want 3", calls.Load())
	}
	url, calls = flaky(t, 2)
	unsafe := client(url, testRetries(newBudget(), &waits), false)
	if _, err := unsafe.GetOrganization(signed(t), &identityv1.GetOrganizationRequest{}); err == nil {
		t.Fatal("a call with side effects was tried again")
	}
	if calls.Load() != 1 {
		t.Fatalf("%d calls, want 1", calls.Load())
	}
}

// Every wait is somewhere between nothing and a ceiling that doubles each try.
func TestRetryJitter(t *testing.T) {
	var waits []time.Duration
	url, _ := flaky(t, 2)
	c := client(url, testRetries(newBudget(), &waits), true)
	if _, err := c.GetOrganization(signed(t), &identityv1.GetOrganizationRequest{}); err != nil {
		t.Fatal(err)
	}
	for i, ceiling := range []time.Duration{100 * time.Millisecond, 200 * time.Millisecond} {
		if waits[i] < 0 || waits[i] >= ceiling {
			t.Fatalf("wait %d was %v, want less than %v", i+1, waits[i], ceiling)
		}
	}
	for try := 1; try < 10; try++ {
		if d := backoff(try, func() float64 { return 0.999 }); d >= time.Second {
			t.Fatalf("try %d waits %v, want under a second", try, d)
		}
	}
}

// When everything fails, the budget runs dry, and the retries stop.
func TestRetryBudget(t *testing.T) {
	var waits []time.Duration
	url, calls := flaky(t, 1000)
	c := client(url, testRetries(newBudget(), &waits), true)
	for range 20 {
		_, _ = c.GetOrganization(signed(t), &identityv1.GetOrganizationRequest{})
	}
	if calls.Load() != 30 {
		t.Fatalf("%d calls for 20 that failed, want 30: ten retries, then none", calls.Load())
	}
}
