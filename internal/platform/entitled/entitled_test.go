package entitled

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// service plays the entitlements service, over real HTTP. It counts the calls,
// and it can go down.
type service struct {
	entitlementsv1connect.UnimplementedEntitlementServiceHandler
	calls atomic.Int32
	down  atomic.Bool
}

func (s *service) GetEntitlements(
	context.Context, *entitlementsv1.GetEntitlementsRequest,
) (*entitlementsv1.GetEntitlementsResponse, error) {
	s.calls.Add(1)
	if s.down.Load() {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("down"))
	}
	return &entitlementsv1.GetEntitlementsResponse{Entitlements: &entitlementsv1.Entitlements{
		Plan: "starter", Limits: map[string]int64{Monitors: 5}, Features: map[string]bool{SSO: false},
	}}, nil
}

// One organization's set is asked for once, and kept until it's old, or until
// the service says it changed. A dead service gets what we knew, and nothing
// known is a no. A key that doesn't exist is an error, and never a quiet no.
func TestCache(t *testing.T) {
	svc := &service{}
	mux := http.NewServeMux()
	mux.Handle(entitlementsv1connect.NewEntitlementServiceHandler(svc))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New(entitlementsv1connect.NewEntitlementServiceClient(srv.Client(), srv.URL),
		slog.New(slog.DiscardHandler))
	now := time.Now()
	c.now = func() time.Time { return now }
	org := uuid.NewV7()
	acme := tenant.With(t.Context(), org)

	began := time.Now()
	if _, err := c.Limit(acme, Monitors); err != nil {
		t.Fatal(err)
	}
	cold, began := time.Since(began), time.Now()
	most, err := c.Limit(acme, Monitors)
	cached := time.Since(began)
	if err != nil || most.Value != 5 || svc.calls.Load() != 1 {
		t.Fatalf("got %v, %v after %d calls, want 5 monitors after 1", most, err, svc.calls.Load())
	}
	t.Logf("a cold lookup took %v, a cached one %v", cold, cached)

	steps := []struct {
		name  string
		do    func()
		calls int32
	}{
		{"still fresh", func() { now = now.Add(fresh - time.Second) }, 1},
		{"too old", func() { now = now.Add(time.Second) }, 2},
		{"changed", func() { c.Forget(org) }, 3},
		{"the service is down", func() { svc.down.Store(true); now = now.Add(fresh) }, 4},
		{"and left alone for a while", func() { now = now.Add(time.Second) }, 4},
	}
	for _, step := range steps {
		step.do()
		most, err := c.Limit(acme, Monitors)
		if err != nil || most.Value != 5 || svc.calls.Load() != step.calls {
			t.Fatalf("%s: got %v, %v after %d calls, want 5 after %d", step.name, most, err,
				svc.calls.Load(), step.calls)
		}
	}

	globex := tenant.With(t.Context(), uuid.NewV7())
	if _, err := c.Limit(globex, Monitors); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("nothing known, and the service down: got %v, want unavailable", err)
	}
	if _, err := c.Limit(acme, "monitor"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("a key that doesn't exist: got %v, want ErrUnknown", err)
	}
	if _, err := c.Has(acme, Monitors); !errors.Is(err, ErrUnknown) {
		t.Fatalf("a limit asked for as a feature: got %v, want ErrUnknown", err)
	}
}
