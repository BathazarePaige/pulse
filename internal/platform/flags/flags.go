// Package flags answers one question for every service: does this code path
// run for the calling organization, right now? Every copy of a service holds
// every flag in memory, so the answer never waits on the network.
package flags

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"log/slog"
	"slices"
	"sync"
	"time"
	"uuid"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// The flags the code reads.
const (
	HeadChecks = "head-checks" // checks ask with HEAD before GET
)

// A Set is every flag, as this copy of a service last heard it.
type Set struct {
	api    entitlementsv1connect.FlagServiceClient
	log    *slog.Logger
	mu     sync.RWMutex
	flags  map[string]flag
	loaded bool
	told   sync.Map // the unknown keys we've logged once
}

// flag is one flag, ready to answer.
type flag struct {
	version int64
	enabled bool
	percent int
	on, off []uuid.UUID
}

// New returns a Set that loads its flags from api. It knows none until Run
// has loaded them, and until then every flag is off.
func New(api entitlementsv1connect.FlagServiceClient, log *slog.Logger) *Set {
	return &Set{api: api, log: log, flags: map[string]flag{}}
}

// Enabled reports whether the code path behind key runs for the organization
// in ctx. It's a map lookup and at most one hash, and it never calls anybody.
func (s *Set) Enabled(ctx context.Context, key string) bool {
	s.mu.RLock()
	f, ok := s.flags[key]
	loaded := s.loaded
	s.mu.RUnlock()
	if !ok {
		// Off is the only answer that's always safe: it's the code we ran yesterday.
		if loaded {
			s.warnOnce(ctx, key)
		}
		return false
	}
	org, _ := tenant.From(ctx)
	switch {
	case !f.enabled:
		return false // the kill switch beats everything
	case slices.Contains(f.off, org):
		return false // a promise not to touch them beats our wish to try
	case slices.Contains(f.on, org):
		return true
	case org == uuid.Nil():
		return f.percent == 100 // work for nobody in particular
	}
	return Bucket(key, org) < f.percent
}

// warnOnce logs a key that no flag has, the first time somebody asks.
func (s *Set) warnOnce(ctx context.Context, key string) {
	if _, told := s.told.LoadOrStore(key, true); !told {
		s.log.WarnContext(ctx, "flags: no such flag, so it's off", "key", key)
	}
}

// Bucket puts an organization in one of a hundred buckets, for one flag. The
// flag's key is in the hash, so every flag picks its own organizations, and
// the same organization always lands in the same bucket.
func Bucket(key string, org uuid.UUID) int {
	sum := sha256.Sum256(append([]byte(key+"/"), org[:]...))
	return int(binary.BigEndian.Uint64(sum[:8]) % 100)
}

// Run returns the background work that keeps the set: it hears every change
// from a minute before it loads the flags, and loads them all again every
// minute. Versions only move forward, so the overlap does no harm.
func (s *Set) Run(bus *events.Bus) func(context.Context) error {
	return func(ctx context.Context) error {
		since := time.Now().Add(-time.Minute)
		go s.reload(ctx)
		return bus.WatchSince(ctx, events.FlagChanged, since, s.heard)
	}
}

// reload loads the flags now, then every minute, and every five seconds while
// that fails. A failure keeps what we have, and nothing at all means all off.
func (s *Set) reload(ctx context.Context) {
	for {
		wait := time.Minute
		if err := s.Load(ctx); err != nil {
			s.log.WarnContext(ctx, "flags: can't load, keeping what we have", "flags", s.count(), "err", err)
			wait = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Load asks the flag service for every flag, and keeps each one that's newer
// than what we have.
func (s *Set) Load(ctx context.Context) error {
	res, err := s.api.ListFlags(ctx, &entitlementsv1.ListFlagsRequest{})
	if err != nil {
		return err
	}
	for _, f := range res.GetFlags() {
		s.apply(f)
	}
	s.mu.Lock()
	s.loaded = true
	s.mu.Unlock()
	return nil
}

// heard is the handler for one flag's change.
func (s *Set) heard(e events.Event) {
	var f entitlementsv1.Flag
	if err := e.Decode(&f); err != nil || !s.apply(&f) {
		return
	}
	s.log.Info("flags: changed", "key", f.GetKey(), "version", f.GetVersion(), "enabled", f.GetEnabled(),
		"percent", f.GetPercent(), "after", time.Since(e.Time).Round(100*time.Microsecond).String())
}

// apply keeps f, unless we hold that flag at its version or a newer one. It
// reports whether f was news.
func (s *Set) apply(f *entitlementsv1.Flag) bool {
	next := flag{
		version: f.GetVersion(), enabled: f.GetEnabled(), percent: int(f.GetPercent()),
		on: parse(f.GetAlwaysOn()), off: parse(f.GetAlwaysOff()),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if held, ok := s.flags[f.GetKey()]; ok && held.version >= next.version {
		return false
	}
	s.flags[f.GetKey()] = next
	return true
}

func (s *Set) count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.flags)
}

func parse(ids []string) []uuid.UUID {
	var orgs []uuid.UUID
	for _, id := range ids {
		if org, err := uuid.Parse(id); err == nil {
			orgs = append(orgs, org)
		}
	}
	return orgs
}
