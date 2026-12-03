package gateway

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"uuid"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/ratelimit"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// The buckets of callers who aren't an organization's programs. They protect
// us, and no plan pays for them, so they're ours to set.
var (
	// A person in our own pages: opening one asks for a dozen things at once.
	personLimit = ratelimit.Limit{Rate: 20, Burst: 100}
	// Somebody we don't know yet, by their address: ten a minute is plenty
	// for a person signing up or logging in, and slow for a guesser.
	strangerLimit = ratelimit.Limit{Rate: 10.0 / 60, Burst: 10}
)

// costs is what an operation takes from a bucket, when it isn't one token.
var costs = map[string]int64{
	"POST /v1/monitors/{monitor_id}/checks": 10, // we visit their site, now
	"POST /v1/exports":                      50, // we read everything they have, everywhere
}

// A policy is one bucket a request takes from: its name in the headers, its
// key in Redis, and its two numbers.
type policy struct {
	name  string
	key   string
	limit ratelimit.Limit
}

// forKey is a key's two buckets: its own, so one runaway script can't use up
// the others' share, and its organization's, so fifty keys don't get fifty
// times the plan. Both come from the plan. Without the plan, there are none.
func (a *API) forKey(ctx context.Context, r *http.Request, key *identityv1.LookupAPIKeyResponse) []policy {
	if a.limits == nil {
		return nil
	}
	org, err := uuid.Parse(key.GetOrganizationId())
	if err != nil {
		return nil
	}
	ctx = tenant.With(ctx, org)
	var n [4]int64
	for i, k := range []string{entitled.KeyRate, entitled.KeyBurst, entitled.APIRate, entitled.APIBurst} {
		limit, err := a.allowed.Limit(ctx, k)
		if err != nil {
			a.unlimited(r, err)
			return nil
		}
		n[i] = limit.Value
	}
	keyLimit := ratelimit.Limit{Rate: float64(n[0]), Burst: n[1]}
	orgLimit := ratelimit.Limit{Rate: float64(n[2]), Burst: n[3]}
	return []policy{
		{"key", "gateway:rate:key:" + key.GetPrefix(), keyLimit},
		{"organization", "gateway:rate:org:" + org.String(), orgLimit},
	}
}

// admit takes what r costs from each of its buckets, and says how they stand
// in the headers of the answer, whatever it is. When one is empty it answers
// 429 itself, and returns false.
func (a *API) admit(w http.ResponseWriter, r *http.Request, policies ...policy) bool {
	if a.limits == nil {
		return true
	}
	cost := cmp.Or(costs[r.Pattern], 1)
	var described, left []string
	for _, p := range policies {
		res, err := a.limits.Take(r.Context(), p.key, p.limit, cost)
		if err != nil {
			a.unlimited(r, err)
			return true
		}
		window := float64(p.limit.Burst) / p.limit.Rate
		described = append(described, fmt.Sprintf("%q;q=%d;w=%d", p.name, p.limit.Burst, whole(window)))
		left = append(left, fmt.Sprintf("%q;a=%d;w=%d", p.name, res.Left, whole(res.Full.Seconds())))
		w.Header().Set("RateLimit-Policy", strings.Join(described, ", "))
		w.Header().Set("RateLimit", strings.Join(left, ", "))
		if !res.Allowed {
			wait := max(whole(res.Wait.Seconds()), 1)
			w.Header().Set("Retry-After", strconv.Itoa(wait))
			answer(w, r, tooMany, fmt.Sprintf("over the %s's limit: try again in %ds", p.name, wait), nil)
			return false
		}
	}
	return true
}

// unlimited lets a request through when its buckets can't be reached. An API
// that's down because its limiter is down is worse than one that's briefly
// unprotected. It says so in the log, at most once every ten seconds.
func (a *API) unlimited(r *http.Request, err error) {
	now, last := time.Now().UnixNano(), a.warned.Load()
	if now-last > int64(10*time.Second) && a.warned.CompareAndSwap(last, now) {
		a.log.WarnContext(r.Context(), "rate limits are off: no buckets", "err", err)
	}
}

// remember keeps, in memory, until when we told a key to wait. Until then,
// we can say no again without asking identity or Redis anything, so a flood
// of noes costs us next to nothing. Only a refusal at the cheapest cost
// counts: a key that can't afford a check by hand may still read a list.
func (a *API) remember(r *http.Request, key, after string) {
	wait, err := strconv.Atoi(after)
	if err == nil && cmp.Or(costs[r.Pattern], 1) == 1 {
		a.told.Store(key, time.Now().Add(time.Duration(wait)*time.Second))
	}
}

// waiting says how much longer a key we told to wait still has to.
func (a *API) waiting(key string) (time.Duration, bool) {
	until, ok := a.told.Load(key)
	if !ok {
		return 0, false
	}
	wait := time.Until(until.(time.Time))
	if wait <= 0 {
		a.told.Delete(key)
		return 0, false
	}
	return wait, true
}

// tooSoon answers a key that comes back before the time we gave it.
func (a *API) tooSoon(w http.ResponseWriter, r *http.Request, wait time.Duration) {
	after := max(whole(wait.Seconds()), 1)
	w.Header().Set("Retry-After", strconv.Itoa(after))
	answer(w, r, tooMany, fmt.Sprintf("we said to wait: try again in %ds", after), nil)
}

// whole is s seconds, rounded up.
func whole(s float64) int {
	return int(math.Ceil(s))
}

// strangers limits a route anybody can call without being known, by the
// address the request comes from: signing up, logging in, a reset.
func (a *API) strangers(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		address := a.client(r).String()
		if a.admit(w, r, policy{"address", "gateway:rate:addr:" + address, strangerLimit}) {
			next(w, r)
		}
	}
}
