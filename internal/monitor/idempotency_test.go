package monitor

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// release is the request a deploy script sends, with the key it sends it with.
func release(key, name string) *monitorv1.CreateMonitorRequest {
	return &monitorv1.CreateMonitorRequest{
		Name: name, Url: "https://release.acme.test/health", IdempotencyKey: key,
	}
}

// count is how many monitors the tenant in ctx has.
func count(t *testing.T, h *Handler, ctx context.Context) int {
	t.Helper()
	monitors, err := h.store.List(ctx, uuid.Nil(), 100)
	if err != nil {
		t.Fatal(err)
	}
	return len(monitors)
}

// The same key and the same request: one monitor, and the second answer is
// the first one, marked as a replay. Without a key, a retry makes another.
func TestCreateOnce(t *testing.T) {
	h := newHandler(t)
	acme, key := as(t, h), uuid.NewV7().String()
	first, err := h.CreateMonitor(acme, release(key, "release 2026.12"))
	if err != nil || first.GetReplayed() {
		t.Fatalf("first: %v %v", first, err)
	}
	again, err := h.CreateMonitor(acme, release(key, "release 2026.12"))
	if err != nil || !again.GetReplayed() || again.GetMonitor().GetId() != first.GetMonitor().GetId() {
		t.Fatalf("again: got %v (%v), want the first monitor, replayed", again, err)
	}
	if n := count(t, h, acme); n != 1 {
		t.Fatalf("%d monitors, want 1", n)
	}
	h.CreateMonitor(acme, release("", "no key"))
	h.CreateMonitor(acme, release("", "no key"))
	if n := count(t, h, acme); n != 3 {
		t.Fatalf("%d monitors, want two more without a key", n)
	}
}

// The same key with a different request is refused, and never answered with
// what the first request got.
func TestKeyReused(t *testing.T) {
	h := newHandler(t)
	acme, key := as(t, h), uuid.NewV7().String()
	h.CreateMonitor(acme, release(key, "release 2026.12"))
	res, err := h.CreateMonitor(acme, release(key, "release 2026.13"))
	if connect.CodeOf(err) != connect.CodeAlreadyExists || res != nil {
		t.Fatalf("got %v %v, want AlreadyExists", res, err)
	}
}

// Ten tries at the same moment, with one key: one monitor. Postgres makes the
// other nine wait for the first, and they get its answer.
func TestTwoAtOnce(t *testing.T) {
	h := newHandler(t)
	acme, key := as(t, h), uuid.NewV7().String()
	var replays atomic.Int64
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			res, err := h.CreateMonitor(acme, release(key, "release 2026.12"))
			if err != nil {
				t.Error(err)
			}
			if res.GetReplayed() {
				replays.Add(1)
			}
		})
	}
	wg.Wait()
	if n := count(t, h, acme); n != 1 || replays.Load() != 9 {
		t.Fatalf("%d monitors and %d replays, want 1 and 9", n, replays.Load())
	}
}

// A key is kept for a day. After that, the same key is a new request.
func TestKeyForgotten(t *testing.T) {
	h := newHandler(t)
	acme, key := as(t, h), uuid.NewV7().String()
	h.CreateMonitor(acme, release(key, "release 2026.12"))
	err := tenant.InTx(acme, h.store.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(acme, "UPDATE idempotency_keys SET created_at = now() - interval '25 hours'")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := h.CreateMonitor(acme, release(key, "release 2026.12"))
	if err != nil || res.GetReplayed() || count(t, h, acme) != 2 {
		t.Fatalf("got %v (%v), want a new monitor a day later", res, err)
	}
}

// A key is only unique inside an organization. Globex's key is not Acme's.
func TestKeysPerOrganization(t *testing.T) {
	h := newHandler(t)
	acme, globex, key := as(t, h), as(t, h), uuid.NewV7().String()
	a, _ := h.CreateMonitor(acme, release(key, "release 2026.12"))
	g, err := h.CreateMonitor(globex, release(key, "release 2026.12"))
	if err != nil || g.GetReplayed() || g.GetMonitor().GetId() == a.GetMonitor().GetId() {
		t.Fatalf("got %v (%v), want Globex's own monitor", g, err)
	}
}
