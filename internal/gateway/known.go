package gateway

import (
	"context"
	"crypto/sha256"
	"sync"
	"time"
	"uuid"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// known remembers what identity said about the keys we've seen lately, so a
// customer's program doesn't cost identity a lookup on every request. A key
// is kept for a few seconds, and forgotten at once when anything about its
// organization changes: a key revoked or rotated, a suspension.
type known struct {
	mu   sync.Mutex
	life time.Duration
	keys map[[32]byte]knownKey // by the key's hash: the secret itself isn't kept
}

type knownKey struct {
	key   *identityv1.LookupAPIKeyResponse
	until time.Time
}

func newKnown(life time.Duration) *known {
	return &known{life: life, keys: map[[32]byte]knownKey{}}
}

// get returns what identity said about secret, while that's still fresh.
func (k *known) get(secret string) (*identityv1.LookupAPIKeyResponse, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	found, ok := k.keys[sha256.Sum256([]byte(secret))]
	if !ok || time.Now().After(found.until) {
		return nil, false
	}
	return found.key, true
}

// put keeps what identity said about secret, for the cache's life.
func (k *known) put(secret string, key *identityv1.LookupAPIKeyResponse) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.keys[sha256.Sum256([]byte(secret))] = knownKey{key: key, until: time.Now().Add(k.life)}
}

// forget drops every key of one organization, and every key past its life.
func (k *known) forget(org uuid.UUID) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	for hash, found := range k.keys {
		if found.key.GetOrganizationId() == org.String() || now.After(found.until) {
			delete(k.keys, hash)
		}
	}
}

// Watch forgets an organization's keys whenever identity says anything about
// it. That's more often than needed, and a forgotten key costs one lookup.
func (a *API) Watch(bus *events.Bus) func(context.Context) error {
	return func(ctx context.Context) error {
		return bus.Watch(ctx, "pulse.identity.>", func(e events.Event) {
			a.known.forget(e.Tenant)
		})
	}
}
