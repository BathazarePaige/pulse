package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"uuid"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/ratelimit"
)

// fakePlans stands in for the entitlements service: every organization is on
// one plan, with these limits.
type fakePlans struct {
	entitlementsv1connect.EntitlementServiceClient // the calls these tests don't make
	limits                                         map[string]int64
}

func (f *fakePlans) GetEntitlements(
	context.Context, *entitlementsv1.GetEntitlementsRequest,
) (*entitlementsv1.GetEntitlementsResponse, error) {
	set := &entitlementsv1.Entitlements{Plan: "pro", Limits: f.limits}
	return &entitlementsv1.GetEntitlementsResponse{Entitlements: set}, nil
}

// pro is a plan's four numbers: a key holds 4 and gets 1 a second back, and
// all of an organization's keys together hold 6.
func pro() *fakePlans {
	return &fakePlans{limits: map[string]int64{
		entitled.KeyRate: 1, entitled.KeyBurst: 4, entitled.APIRate: 1, entitled.APIBurst: 6,
	}}
}

// limited is a gateway with buckets in memory, and the plan plans.
func limited(plans *fakePlans, keys *fakeKeys, monitors *fakeMonitors) *API {
	return New(quiet, signer, Clients{
		Auth: &fakeAuth{session: ada(true)}, Keys: keys, Monitors: monitors, Plans: plans,
		Limits: ratelimit.NewMemory(), Allowed: entitled.New(plans, quiet),
	}, false)
}

// A key's burst goes through, every answer says how the buckets stand, and
// then it's a 429 problem with a Retry-After, and the service never hears it.
func TestKeyBucket(t *testing.T) {
	monitors := &fakeMonitors{}
	gw := limited(pro(), &fakeKeys{org: uuid.NewV7().String()}, monitors).Handler()
	for i := range 4 {
		rec := call(gw, "GET", "/v1/monitors", "", "Authorization", "Bearer "+theKey)
		want := fmt.Sprintf(`"key";a=%d;w=`, 3-i)
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("RateLimit"), want) ||
			rec.Header().Get("RateLimit-Policy") != `"key";q=4;w=4, "organization";q=6;w=6` {
			t.Fatalf("request %d: got %d %v", i+1, rec.Code, rec.Header())
		}
	}
	monitors.ctx = nil
	rec := call(gw, "GET", "/v1/monitors", "", "Authorization", "Bearer "+theKey)
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "1" || monitors.ctx != nil ||
		!strings.Contains(rec.Body.String(), problems+"too-many-requests") {
		t.Fatalf("past the burst: got %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
}

// A check by hand costs ten, so a key that holds four can't run one at all.
func TestCost(t *testing.T) {
	gw := limited(pro(), &fakeKeys{org: uuid.NewV7().String()}, &fakeMonitors{}).Handler()
	path := "/v1/monitors/" + uuid.NewV7().String() + "/checks"
	if rec := call(gw, "POST", path, "", "Authorization", "Bearer "+theKey); rec.Code != 429 {
		t.Fatalf("a check that costs 10 from a bucket of 4: got %d", rec.Code)
	}
	if rec := call(gw, "GET", "/v1/monitors", "", "Authorization", "Bearer "+theKey); rec.Code != 200 {
		t.Fatalf("a list that costs 1: got %d", rec.Code)
	}
}

// The plan says how big the buckets are, and an override changes them as soon
// as the client forgets what it knew: no restart.
func TestBucketFromThePlan(t *testing.T) {
	plans, keys := pro(), &fakeKeys{org: uuid.NewV7().String()}
	api := limited(plans, keys, &fakeMonitors{})
	gw := api.Handler()
	rec := call(gw, "GET", "/v1/monitors", "", "Authorization", "Bearer "+theKey)
	if rec.Header().Get("RateLimit-Policy") != `"key";q=4;w=4, "organization";q=6;w=6` {
		t.Fatalf("got %q", rec.Header().Get("RateLimit-Policy"))
	}
	plans.limits = map[string]int64{
		entitled.KeyRate: 10, entitled.KeyBurst: 40, entitled.APIRate: 25, entitled.APIBurst: 100,
	}
	api.allowed.Forget(uuid.MustParse(keys.org))
	rec = call(gw, "GET", "/v1/monitors", "", "Authorization", "Bearer "+theKey)
	if rec.Header().Get("RateLimit-Policy") != `"key";q=40;w=4, "organization";q=100;w=4` {
		t.Fatalf("after an override: got %q", rec.Header().Get("RateLimit-Policy"))
	}
}

// broken is a Limiter whose Redis has gone away.
type broken struct{}

func (broken) Take(context.Context, string, ratelimit.Limit, int64) (ratelimit.Result, error) {
	return ratelimit.Result{}, errors.New("dial tcp: connection refused")
}

// Without its buckets the gateway lets requests through, unlimited, rather
// than taking the API down with them.
func TestBucketsAway(t *testing.T) {
	plans := pro()
	gw := New(quiet, signer, Clients{
		Auth: &fakeAuth{}, Keys: &fakeKeys{org: uuid.NewV7().String()}, Monitors: &fakeMonitors{},
		Plans: plans, Limits: broken{}, Allowed: entitled.New(plans, quiet),
	}, false).Handler()
	for range 10 {
		rec := call(gw, "GET", "/v1/monitors", "", "Authorization", "Bearer "+theKey)
		if rec.Code != 200 || rec.Header().Get("RateLimit") != "" {
			t.Fatalf("got %d %v, want a 200 with no limits", rec.Code, rec.Header())
		}
	}
}

// A person in our own pages has a bucket of their own, and a looser one.
func TestPersonBucket(t *testing.T) {
	gw := limited(pro(), &fakeKeys{}, &fakeMonitors{}).Handler()
	rec := call(gw, "GET", "/v1/monitors", "", "Cookie", "pulse_session=adas-token")
	if rec.Code != 200 || rec.Header().Get("RateLimit-Policy") != `"person";q=100;w=5` {
		t.Fatalf("got %d %v", rec.Code, rec.Header())
	}
}

// Strangers are limited by their address: ten logins, then a 429. A forged
// X-Forwarded-For buys nothing, because we run no proxy that would set it.
func TestStrangers(t *testing.T) {
	gw := limited(pro(), &fakeKeys{}, &fakeMonitors{}).Handler()
	body := `{"email": "ada@acme.test", "password": "a guess", "organization": "acme"}`
	for i := range 12 {
		forged := fmt.Sprintf("203.0.113.%d", i)
		rec := call(gw, "POST", "/v1/login", body, "X-Forwarded-For", forged)
		if limited := rec.Code == 429; limited != (i >= 10) {
			t.Fatalf("login %d from %s: got %d", i+1, forged, rec.Code)
		}
	}
}

// The client's address: the connection's, unless that's a proxy of ours, and
// then the right-most address in X-Forwarded-For that isn't one of ours.
func TestClientAddress(t *testing.T) {
	lb := netip.MustParsePrefix("10.0.0.0/8")
	for _, c := range []struct {
		peer, forwarded string
		proxies         []netip.Prefix
		want            string
	}{
		{"198.51.100.7:4000", "", nil, "198.51.100.7"},
		{"198.51.100.7:4000", "1.2.3.4", nil, "198.51.100.7"},                           // nobody may say
		{"10.0.0.2:4000", "198.51.100.7", []netip.Prefix{lb}, "198.51.100.7"},           // our balancer says
		{"10.0.0.2:4000", "1.2.3.4, 198.51.100.7", []netip.Prefix{lb}, "198.51.100.7"},  // a forged one
		{"10.0.0.2:4000", "198.51.100.7, 10.0.0.9", []netip.Prefix{lb}, "198.51.100.7"}, // two of ours
		{"10.0.0.2:4000", "nonsense", []netip.Prefix{lb}, "10.0.0.2"},
		{"[::ffff:198.51.100.7]:4000", "", nil, "198.51.100.7"},
	} {
		a := (&API{}).Behind(c.proxies)
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := a.client(r).String(); got != c.want {
			t.Errorf("from %s, forwarded for %q: got %s, want %s", c.peer, c.forwarded, got, c.want)
		}
	}
}
