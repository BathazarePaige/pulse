package crypt_test

import (
	"errors"
	"testing"
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/crypt/crypttest"
)

func secretOf(org uuid.UUID) crypt.Field {
	return crypt.Field{Tenant: org, Table: "webhook_endpoints", Column: "secret", Row: "1"}
}

// A root key wraps for one owner: a wrapped key moved to another doesn't unwrap.
func TestKeeperBindsTheOwner(t *testing.T) {
	keeper := crypttest.Keeper(t)
	w, err := keeper.Wrap(t.Context(), "notify/acme/1", []byte("a data key, thirty two bytes...."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := keeper.Unwrap(t.Context(), "notify/globex/1", w); err == nil {
		t.Fatal("unwrapped for another owner")
	}
	other := crypttest.Keeper(t, crypttest.R2)
	if _, err := other.Unwrap(t.Context(), "notify/acme/1", w); !errors.Is(err, crypt.ErrNoRoot) {
		t.Fatalf("a keeper without r1: %v", err)
	}
}

// The first seal makes the tenant's data key, and every later one uses it.
func TestKeysSealAndOpen(t *testing.T) {
	keys, org := crypttest.Keys(t, "notify"), uuid.New()
	sealed, err := keys.Seal(t.Context(), secretOf(org), "whsec_one")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := keys.Open(t.Context(), secretOf(org), sealed)
	if err != nil || plain != "whsec_one" {
		t.Fatalf("open: %q, %v", plain, err)
	}
	// Another copy of the service, with nothing in its memory, opens it too.
	if _, err := crypttest.Keys(t, "notify").Open(t.Context(), secretOf(org), sealed); err != nil {
		t.Fatal(err)
	}
}

// A new data key seals from now on, and what the old one sealed still opens.
func TestRotateATenantsKey(t *testing.T) {
	keys, org := crypttest.Keys(t, "notify"), uuid.New()
	before, _ := keys.Seal(t.Context(), secretOf(org), "whsec_before")
	version, err := keys.Rotate(t.Context(), org)
	if err != nil || version != 2 {
		t.Fatalf("rotate: version %d, %v", version, err)
	}
	after, _ := keys.Seal(t.Context(), secretOf(org), "whsec_after")
	if after[:5] != crypt.Prefix(2) || before[:5] != crypt.Prefix(1) {
		t.Fatalf("sealed as %.5s and %.5s", before, after)
	}
	for sealed, want := range map[string]string{before: "whsec_before", after: "whsec_after"} {
		if plain, err := keys.Open(t.Context(), secretOf(org), sealed); err != nil || plain != want {
			t.Fatalf("open: %q, %v", plain, err)
		}
	}
}

// A new root key: every data key is wrapped again, nothing sealed changes,
// and the old root can go once it wraps nothing.
func TestRewrapAndRetire(t *testing.T) {
	org := uuid.New()
	old := crypttest.Keys(t, "notify", crypttest.R1, crypttest.R2)
	sealed, _ := old.Seal(t.Context(), secretOf(org), "whsec_one")

	keys := crypttest.Keys(t, "notify", crypttest.R2, crypttest.R1)
	// A stack on this laptop may have left keys under roots that tests don't hold.
	if _, err := keys.Rewrap(t.Context()); err != nil && !errors.Is(err, crypt.ErrNoRoot) {
		t.Fatal(err)
	}
	roots, err := keys.Roots(t.Context())
	if err != nil || roots["test2"] == 0 {
		t.Fatalf("roots %v, %v", roots, err)
	}
	// r1 is retired: a keeper with r2 alone still opens what r1 used to wrap.
	retired := crypttest.Keys(t, "notify", crypttest.R2)
	if _, err := retired.Open(t.Context(), secretOf(org), sealed); err != nil {
		t.Fatal(err)
	}
}

// Destroying a tenant's keys is the end of every value they sealed, even in
// a copy that had the key in memory, once it hears.
func TestDestroy(t *testing.T) {
	keys, org := crypttest.Keys(t, "notify"), uuid.New()
	sealed, _ := keys.Seal(t.Context(), secretOf(org), "whsec_one")
	if n, err := keys.Destroy(t.Context(), org); err != nil || n != 1 {
		t.Fatalf("destroyed %d, %v", n, err)
	}
	if _, err := keys.Open(t.Context(), secretOf(org), sealed); !errors.Is(err, crypt.ErrNoKey) {
		t.Fatalf("open after destroy: %v", err)
	}
	another := crypttest.Keys(t, "notify")
	if _, err := another.Open(t.Context(), secretOf(org), sealed); !errors.Is(err, crypt.ErrNoKey) {
		t.Fatalf("open in another copy: %v", err)
	}
}
