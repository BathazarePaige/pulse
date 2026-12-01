package identity

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/redis/redistest"
)

// The counting is done by a real Redis: its transaction, and its clock.
func TestThrottle(t *testing.T) {
	rdb := redistest.Open(t)
	throttle := NewThrottle(rdb, slog.New(slog.DiscardHandler))
	ctx := t.Context()
	// An email and an address that no other run of this test has used.
	run := uuid.NewV7().String()
	ada, office, home := "ada-"+run+"@acme.test", "office-"+run, "home-"+run
	t.Cleanup(func() {
		keys, _ := rdb.Keys(context.Background(), "identity:login:*"+run+"*").Result()
		rdb.Del(context.Background(), keys...)
	})

	for n := 1; n <= maxPerEmail; n++ {
		if wait := throttle.Attempt(ctx, ada, office); wait != 0 {
			t.Fatalf("attempt %d has to wait %s, and %d are allowed", n, wait, maxPerEmail)
		}
	}
	wait := throttle.Attempt(ctx, ada, office)
	if wait <= loginWindow-time.Minute || wait > loginWindow {
		t.Fatalf("one attempt too many has to wait %s, want about %s", wait, loginWindow)
	}
	// Another address doesn't help: the count is on the account.
	if throttle.Attempt(ctx, ada, home) == 0 {
		t.Fatal("the same account from another address got another guess")
	}
	// A login that works wipes the account's count, and only that.
	throttle.Forgive(ctx, ada)
	if wait := throttle.Attempt(ctx, ada, home); wait != 0 {
		t.Fatalf("after a good login: has to wait %s", wait)
	}

	// One address, trying one account after another.
	for n := 3; n <= maxPerAddress; n++ {
		if wait := throttle.Attempt(ctx, fmt.Sprintf("user-%d-%s", n, run), home); wait != 0 {
			t.Fatalf("attempt %d from one address has to wait %s", n, wait)
		}
	}
	if throttle.Attempt(ctx, "one-more-"+run, home) == 0 {
		t.Fatalf("more than %d attempts from one address, and nobody said wait", maxPerAddress)
	}
}

// With Redis gone, logins go through. The service says so in its log.
func TestThrottleWithoutRedis(t *testing.T) {
	rdb := redistest.Open(t)
	throttle := NewThrottle(rdb, slog.New(slog.DiscardHandler))
	rdb.Close()
	for range maxPerEmail + 1 {
		if wait := throttle.Attempt(t.Context(), "ada@acme.test", "office"); wait != 0 {
			t.Fatalf("without Redis: has to wait %s", wait)
		}
	}
}
