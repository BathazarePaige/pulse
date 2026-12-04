package gateway

import (
	"testing"
	"time"
	"uuid"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
)

// A key is remembered for the cache's life, and forgotten at once when its
// organization changes. Another organization's keys stay.
func TestKnown(t *testing.T) {
	acme, globex := uuid.New(), uuid.New()
	k := newKnown(50 * time.Millisecond)
	k.put("pulse_acme", &identityv1.LookupAPIKeyResponse{OrganizationId: acme.String()})
	k.put("pulse_globex", &identityv1.LookupAPIKeyResponse{OrganizationId: globex.String()})
	if _, ok := k.get("pulse_acme"); !ok {
		t.Fatal("a key we were just told about isn't known")
	}
	k.forget(acme)
	if _, ok := k.get("pulse_acme"); ok {
		t.Fatal("a key is still known after its organization changed")
	}
	if _, ok := k.get("pulse_globex"); !ok {
		t.Fatal("another organization's key was forgotten too")
	}
	time.Sleep(60 * time.Millisecond)
	if _, ok := k.get("pulse_globex"); ok {
		t.Fatal("a key is still known after the cache's life")
	}
}
