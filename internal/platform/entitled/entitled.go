// Package entitled answers one question for every service: may the calling
// organization do this? It asks the entitlements service once, keeps the
// answer in memory, and forgets it the moment the answer changes.
package entitled

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
	"uuid"

	"connectrpc.com/connect"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// The keys, as the entitlements service names them.
const (
	Monitors       = "monitors"             // how many monitors
	MinInterval    = "min_interval_seconds" // the shortest time between two checks
	Members        = "members"              // how many people on the team
	ChecksInFlight = "checks_in_flight"     // how many of its checks may run at once
	SSO            = "sso"                  // single sign-on

	ChecksPerPeriod = "checks_per_period" // checks a billing period includes
	ChecksOverage   = "checks_overage"    // past them, checks run and are billed

	APIRate  = "api_rate"      // API requests a second, for all of an organization's keys
	APIBurst = "api_burst"     // how many of them at once
	KeyRate  = "api_key_rate"  // API requests a second, for one key
	KeyBurst = "api_key_burst" // how many of them at once

	HistoryDays = "history_days" // how far back a report may look, in days
)

const (
	fresh = 30 * time.Second // how long an answer counts before we ask again
	pause = 5 * time.Second  // how long we leave a service alone that didn't answer
)

// ErrUnknown is a key the entitlements service doesn't have. It's a bug in
// our code, so it's an error, and never a quiet no.
var ErrUnknown = errors.New("entitled: no such key")

// A Client asks the entitlements service for the calling organization's set,
// and keeps every answer in memory for a little while.
type Client struct {
	api   entitlementsv1connect.EntitlementServiceClient
	log   *slog.Logger
	now   func() time.Time
	mu    sync.Mutex
	known map[uuid.UUID]answer
	epoch uint64 // goes up every time something is forgotten
}

// An answer is one organization's set, and when we ask again.
type answer struct {
	set   *entitlementsv1.Entitlements
	at    time.Time
	until time.Time
}

// New returns a Client that asks api.
func New(api entitlementsv1connect.EntitlementServiceClient, log *slog.Logger) *Client {
	return &Client{api: api, log: log, now: time.Now, known: map[uuid.UUID]answer{}}
}

// A Limit is how far the organization may go, and the plan that says so.
type Limit struct {
	Value int64
	Plan  string
}

// Limit returns the calling organization's limit for key.
func (c *Client) Limit(ctx context.Context, key string) (Limit, error) {
	set, err := c.set(ctx)
	if err != nil {
		return Limit{}, err
	}
	n, ok := set.GetLimits()[key]
	if !ok {
		return Limit{}, fmt.Errorf("%w: %q is not a limit", ErrUnknown, key)
	}
	return Limit{Value: n, Plan: set.GetPlan()}, nil
}

// Has reports whether the calling organization may use the feature key.
func (c *Client) Has(ctx context.Context, key string) (bool, error) {
	set, err := c.set(ctx)
	if err != nil {
		return false, err
	}
	on, ok := set.GetFeatures()[key]
	if !ok {
		return false, fmt.Errorf("%w: %q is not a feature", ErrUnknown, key)
	}
	return on, nil
}

// set returns the calling organization's set: from memory while it's fresh,
// else from the service. When the service can't answer, what we knew before
// still counts. When we never knew anything, the answer is no.
func (c *Client) set(ctx context.Context) (*entitlementsv1.Entitlements, error) {
	org, ok := tenant.From(ctx)
	if !ok {
		return nil, tenant.ErrNoTenant
	}
	c.mu.Lock()
	known, ok := c.known[org]
	epoch := c.epoch
	c.mu.Unlock()
	if ok && c.now().Before(known.until) {
		return known.set, nil
	}

	res, err := c.api.GetEntitlements(ctx, &entitlementsv1.GetEntitlementsRequest{})
	if err != nil {
		if !ok {
			c.log.WarnContext(ctx, "entitled: no answer, and nothing known", "err", err)
			unknown := errors.New("can't check the plan right now")
			return nil, connect.NewError(connect.CodeUnavailable, unknown)
		}
		c.log.WarnContext(ctx, "entitled: no answer, using what we knew", "age",
			c.now().Sub(known.at).Round(time.Second).String(), "err", err)
		c.keep(org, epoch, answer{set: known.set, at: known.at, until: c.now().Add(pause)})
		return known.set, nil
	}
	set := res.GetEntitlements()
	until := c.now().Add(fresh)
	for _, ends := range set.GetOverrides() {
		if end := ends.AsTime(); end.Before(until) {
			until = end
		}
	}
	c.keep(org, epoch, answer{set: set, at: c.now(), until: until})
	return set, nil
}

// keep remembers an answer, unless something was forgotten while we asked:
// then the answer may be old already, and the next call asks again.
func (c *Client) keep(org uuid.UUID, epoch uint64, a answer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.epoch == epoch {
		c.known[org] = a
	}
}

// Forget drops what we know about org, so the next call asks the service.
func (c *Client) Forget(org uuid.UUID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.known, org)
	c.epoch++
}

// Watch returns the background work that forgets an organization the moment
// the entitlements service says that its set has changed.
func (c *Client) Watch(bus *events.Bus) func(context.Context) error {
	return func(ctx context.Context) error {
		return bus.Watch(ctx, events.EntitlementsChanged, func(e events.Event) {
			c.Forget(e.Tenant)
			c.log.InfoContext(ctx, "entitled: changed, forgotten", "tenant", e.Tenant,
				"after", time.Since(e.Time).Round(time.Millisecond).String())
		})
	}
}

// Refuse is the error for something the organization's plan doesn't allow. It
// names the key, so the gateway knows that a bigger plan would fix it.
func Refuse(key, msg string) error {
	err := connect.NewError(connect.CodeFailedPrecondition, errors.New(msg))
	if detail, derr := connect.NewErrorDetail(&entitlementsv1.NotEntitled{Key: key}); derr == nil {
		err.AddDetail(detail)
	}
	return err
}

// Refused reports whether err is a refusal from Refuse, and for which key.
func Refused(err error) (key string, ok bool) {
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		return "", false
	}
	for _, detail := range cerr.Details() {
		if v, err := detail.Value(); err == nil {
			if not, ok := v.(*entitlementsv1.NotEntitled); ok {
				return not.GetKey(), true
			}
		}
	}
	return "", false
}
