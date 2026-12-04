package flags

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"uuid"

	"connectrpc.com/connect"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// with returns a Set that holds these flags, as if it had loaded them.
func with(t *testing.T, log *slog.Logger, flags ...*entitlementsv1.Flag) *Set {
	t.Helper()
	s := New(nil, log)
	for _, f := range flags {
		s.apply(f)
	}
	s.loaded = true
	return s
}

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

// What each rule says, in the order Enabled asks them.
func TestEnabled(t *testing.T) {
	acme, globex := uuid.NewV7(), uuid.NewV7()
	ids := func(orgs ...uuid.UUID) []string {
		var out []string
		for _, org := range orgs {
			out = append(out, org.String())
		}
		return out
	}
	tests := []struct {
		name string
		flag *entitlementsv1.Flag
		want bool
	}{
		{"off", &entitlementsv1.Flag{Key: "x"}, false},
		{"on for everybody", &entitlementsv1.Flag{Key: "x", Enabled: true, Percent: 100}, true},
		{"on for nobody", &entitlementsv1.Flag{Key: "x", Enabled: true}, false},
		{"unknown", &entitlementsv1.Flag{Key: "y", Enabled: true, Percent: 100}, false},
		{"named in", &entitlementsv1.Flag{Key: "x", Enabled: true, AlwaysOn: ids(globex, acme)}, true},
		{"named out", &entitlementsv1.Flag{Key: "x", Enabled: true, Percent: 100,
			AlwaysOff: ids(acme)}, false},
		{"named both ways", &entitlementsv1.Flag{Key: "x", Enabled: true, AlwaysOn: ids(acme),
			AlwaysOff: ids(acme)}, false},
		{"named in, and killed", &entitlementsv1.Flag{Key: "x", AlwaysOn: ids(acme)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := with(t, quiet(), tt.flag)
			if got := s.Enabled(tenant.With(t.Context(), acme), "x"); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// A flag nobody has heard of is off, and says so once. Before anything has
// loaded, every flag is off, quietly.
func TestUnknownIsOff(t *testing.T) {
	var logged bytes.Buffer
	s := with(t, slog.New(slog.NewTextHandler(&logged, nil)))
	ctx := tenant.With(t.Context(), uuid.NewV7())
	for range 3 {
		if s.Enabled(ctx, "head-check") {
			t.Fatal("a flag nobody has heard of is on")
		}
	}
	if n := strings.Count(logged.String(), "no such flag"); n != 1 {
		t.Fatalf("logged %d times, want once:\n%s", n, logged.String())
	}
	cold := New(nil, slog.New(slog.NewTextHandler(&logged, nil)))
	if cold.Enabled(ctx, checkout) || strings.Count(logged.String(), "no such flag") != 1 {
		t.Fatal("before the first load, a flag must be off, and nothing logged")
	}
}

// at returns the share of orgs that a flag at percent is on for, and which ones.
func at(t *testing.T, key string, percent int32, orgs []uuid.UUID) (float64, map[uuid.UUID]bool) {
	s := with(t, quiet(), &entitlementsv1.Flag{Key: key, Enabled: true, Percent: percent})
	on := map[uuid.UUID]bool{}
	for _, org := range orgs {
		if s.Enabled(tenant.With(t.Context(), org), key) {
			on[org] = true
		}
	}
	return float64(len(on)) / float64(len(orgs)) * 100, on
}

func many(n int) []uuid.UUID {
	orgs := make([]uuid.UUID, n)
	for i := range orgs {
		orgs[i] = uuid.NewV7()
	}
	return orgs
}

// Over ten thousand made-up organizations, a percentage is that share of them,
// and raising it only ever adds organizations: nobody who had it loses it.
func TestRolloutOnlyAdds(t *testing.T) {
	orgs := many(10_000)
	var before map[uuid.UUID]bool
	for _, percent := range []int32{10, 20, 50, 100} {
		share, on := at(t, checkout, percent, orgs)
		t.Logf("%3d%%: on for %5d of %d, %.1f%%", percent, len(on), len(orgs), share)
		if share < float64(percent)-1.5 || share > float64(percent)+1.5 {
			t.Errorf("at %d%% it's on for %.1f%%", percent, share)
		}
		for org := range before {
			if !on[org] {
				t.Fatalf("at %d%%, %v lost it", percent, org)
			}
		}
		before = on
	}
}

// Two flags at ten percent each pick their own tenth: about one organization in
// a hundred has both, and not the same unlucky tenth every time.
func TestFlagsPickTheirOwn(t *testing.T) {
	orgs := many(10_000)
	_, a := at(t, checkout, 10, orgs)
	_, b := at(t, "new-dashboard", 10, orgs)
	both := 0
	for org := range a {
		if b[org] {
			both++
		}
	}
	share := float64(both) / float64(len(orgs)) * 100
	t.Logf("both flags: %d of %d, %.1f%%", both, len(orgs), share)
	if share > 2 {
		t.Fatalf("%.1f%% have both, want about 1%%", share)
	}
}

// snapshot plays the flag service: ListFlags answers with these flags.
type snapshot []*entitlementsv1.Flag

func (s snapshot) ListFlags(
	context.Context, *entitlementsv1.ListFlagsRequest,
) (*entitlementsv1.ListFlagsResponse, error) {
	return &entitlementsv1.ListFlagsResponse{Flags: s}, nil
}

func (snapshot) SetFlag(
	context.Context, *entitlementsv1.SetFlagRequest,
) (*entitlementsv1.SetFlagResponse, error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("not here"))
}

// A flag's version only moves forward. An old event after a newer snapshot
// changes nothing, and a snapshot older than an event we heard changes nothing.
func TestVersionsOnlyMoveForward(t *testing.T) {
	on := &entitlementsv1.Flag{Key: checkout, Enabled: true, Percent: 100, Version: 7}
	killed := &entitlementsv1.Flag{Key: checkout, Version: 8}
	old := &entitlementsv1.Flag{Key: checkout, Enabled: true, Percent: 100, Version: 6}
	ctx := tenant.With(t.Context(), uuid.NewV7())

	s := New(snapshot{on}, quiet())
	if err := s.Load(ctx); err != nil || !s.Enabled(ctx, checkout) {
		t.Fatalf("after the snapshot: %v, want it on", err)
	}
	if s.apply(old) || !s.Enabled(ctx, checkout) {
		t.Fatal("an old event after a newer snapshot changed the flag")
	}
	if !s.apply(killed) || s.Enabled(ctx, checkout) {
		t.Fatal("a newer event didn't turn it off")
	}
	if err := s.Load(ctx); err != nil || s.Enabled(ctx, checkout) {
		t.Fatal("an older snapshot turned it back on")
	}
}

func BenchmarkEnabled(b *testing.B) {
	s := New(nil, quiet())
	s.apply(&entitlementsv1.Flag{Key: checkout, Enabled: true, Percent: 50, Version: 1})
	s.loaded = true
	ctx := tenant.With(b.Context(), uuid.NewV7())
	for b.Loop() {
		s.Enabled(ctx, checkout)
	}
}

// checkout is a flag for the tests: Pulse has none right now.
const checkout = "new-checkout"
