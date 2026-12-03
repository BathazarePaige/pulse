package identity

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// What a whole key looks like: the start, twelve letters anybody may see, and the secret.
var keyRE = regexp.MustCompile(`^pulse_[a-z2-7]{12}_[A-Z2-7]{26}$`)

// newKeys returns the key handler on the real database, and the context of
// Ada, who owns a new organization.
func newKeys(t *testing.T) (*APIKeyHandler, context.Context) {
	t.Helper()
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	return NewAPIKeyHandler(tm.auth.store), tm.as(t, ada)
}

// makeKey makes a key as ctx, with these scopes, and returns the answer.
func makeKey(
	t *testing.T, h *APIKeyHandler, ctx context.Context, scopes ...string,
) *identityv1.CreateAPIKeyResponse {
	t.Helper()
	res, err := h.CreateAPIKey(ctx, &identityv1.CreateAPIKeyRequest{Name: "deploy script", Scopes: scopes})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// lookup asks for a key the way the gateway does: with no tenant, and nobody's token.
func lookup(h *APIKeyHandler, key string) (*identityv1.LookupAPIKeyResponse, error) {
	nobody := authn.With(context.Background(), authn.Claims{Subject: "anonymous"})
	return h.LookupAPIKey(nobody, &identityv1.LookupAPIKeyRequest{Key: key})
}

// A key is shown once, kept as a hash, and found by its whole value only.
func TestAPIKeys(t *testing.T) {
	h, ada := newKeys(t)
	res := makeKey(t, h, ada, authz.MonitorsRead)
	secret := res.GetSecret()
	if !keyRE.MatchString(secret) || !strings.HasPrefix(secret, res.GetKey().GetPrefix()+"_") {
		t.Fatalf("got the key %q with the prefix %q", secret, res.GetKey().GetPrefix())
	}

	// The row has the secret's SHA-256, and the secret is nowhere in it.
	_, plain, _ := splitKey(secret)
	var hash []byte
	var row string
	err := tenant.InTx(ada, h.store.db, func(tx pgx.Tx) error {
		return tx.QueryRow(ada, "SELECT secret_hash, k::text FROM api_keys k WHERE id = $1",
			res.GetKey().GetId()).Scan(&hash, &row)
	})
	if err != nil || string(hash) != string(hashSecret(plain)) || strings.Contains(row, plain) {
		t.Fatalf("the row is %s (err: %v), want the secret's hash and not the secret", row, err)
	}

	// The list knows the key, and never its secret.
	list, err := h.ListAPIKeys(ada, &identityv1.ListAPIKeysRequest{})
	listed, _ := protojson.Marshal(list)
	if err != nil || len(list.GetKeys()) != 1 || strings.Contains(string(listed), plain) {
		t.Fatalf("got %s (err: %v)", listed, err)
	}

	// The whole key finds its organization and its scopes. Anything else is
	// the same not_found, with the same words.
	found, err := lookup(h, secret)
	org, _ := tenant.From(ada)
	if err != nil || found.GetOrganizationId() != org.String() ||
		found.GetScopes()[0] != authz.MonitorsRead {
		t.Fatalf("got %v, %v", found, err)
	}
	for name, key := range map[string]string{
		"a wrong secret": res.GetKey().GetPrefix() + "_" + strings.Repeat("A", 26),
		"a cut-off key":  secret[:len(secret)-4],
		"a made-up key":  "pulse_aaaaaaaaaaaa_" + strings.Repeat("B", 26),
		"no key at all":  "",
	} {
		if _, err := lookup(h, key); connect.CodeOf(err) != connect.CodeNotFound ||
			!strings.Contains(err.Error(), ErrNoKey.Error()) {
			t.Errorf("%s: got %v, want not_found", name, err)
		}
	}
}

// A key can do what the public API does, and no more than whoever makes it.
func TestAPIKeyScopes(t *testing.T) {
	h, ada := newKeys(t)
	_, err := h.CreateAPIKey(ada, &identityv1.CreateAPIKeyRequest{
		Name: "pay the bill", Scopes: []string{authz.BillingManage},
	})
	refused(t, "a key that pays", err, connect.CodeInvalidArgument)
	_, err = h.CreateAPIKey(ada, &identityv1.CreateAPIKeyRequest{Name: "nothing"})
	refused(t, "a key with no scopes", err, connect.CodeInvalidArgument)

	// Somebody whose own role can read monitors and manage keys, and not write.
	who, _ := authn.From(ada)
	who.Permissions = []string{authz.MonitorsRead, authz.APIKeysManage}
	reader := authn.With(ada, who)
	_, err = h.CreateAPIKey(reader, &identityv1.CreateAPIKeyRequest{
		Name: "more than me", Scopes: []string{authz.MonitorsWrite},
	})
	refused(t, "a key that can do more than its maker", err, connect.CodePermissionDenied)

	// And a key never makes another key.
	who.Subject = authn.KeySubject + "pulse_aaaaaaaaaaaa"
	_, err = h.CreateAPIKey(authn.With(ada, who), &identityv1.CreateAPIKeyRequest{
		Name: "a copy", Scopes: []string{authz.MonitorsRead},
	})
	refused(t, "a key made by a key", err, connect.CodePermissionDenied)

	// A security team's tools read the audit trail with a key of their own,
	// and the key's name is what the trail calls it.
	res, err := h.CreateAPIKey(ada, &identityv1.CreateAPIKeyRequest{
		Name: "our SIEM", Scopes: []string{authz.AuditRead},
	})
	if err != nil {
		t.Fatal(err)
	}
	found, err := lookup(h, res.GetSecret())
	scopes := []string{authz.AuditRead}
	if err != nil || !slices.Equal(found.GetScopes(), scopes) || found.GetName() != "our SIEM" {
		t.Fatalf("got %v, %v", found, err)
	}
}

// Revoked is gone from the next lookup on. A rotation keeps the old secret for
// the overlap and no longer, and an expired key is no key.
func TestAPIKeysEnd(t *testing.T) {
	h, ada := newKeys(t)
	now := time.Now()
	at := func(key string, when time.Time) error {
		prefix, secret, _ := splitKey(key)
		_, err := h.store.APIKey(context.Background(), prefix, hashSecret(secret), when)
		return err
	}

	revoked := makeKey(t, h, ada, authz.MonitorsRead)
	for range 2 { // revoking twice is no error
		req := &identityv1.RevokeAPIKeyRequest{Id: revoked.GetKey().GetId()}
		if _, err := h.RevokeAPIKey(ada, req); err != nil {
			t.Fatal(err)
		}
	}
	if err := at(revoked.GetSecret(), now); err != ErrNoKey {
		t.Fatalf("a revoked key: got %v", err)
	}

	old := makeKey(t, h, ada, authz.MonitorsRead)
	overlap := int32(60)
	rotated, err := h.RotateAPIKey(ada, &identityv1.RotateAPIKeyRequest{
		Id: old.GetKey().GetId(), OverlapSeconds: &overlap,
	})
	if err != nil || rotated.GetKey().GetPrefix() != old.GetKey().GetPrefix() {
		t.Fatalf("got %v, %v, want the same key with a new secret", rotated, err)
	}
	for _, tt := range []struct {
		key  string
		when time.Time
		ok   bool
	}{
		{old.GetSecret(), now, true},
		{rotated.GetSecret(), now, true},
		{old.GetSecret(), now.Add(2 * time.Minute), false},
		{rotated.GetSecret(), now.Add(2 * time.Minute), true},
	} {
		if err := at(tt.key, tt.when); (err == nil) != tt.ok {
			t.Errorf("%s at %s: got %v, want ok %v", tt.key[:18], tt.when.Format(time.TimeOnly), err, tt.ok)
		}
	}

	soon, err := h.CreateAPIKey(ada, &identityv1.CreateAPIKeyRequest{
		Name: "for a day", Scopes: []string{authz.MonitorsRead},
		ExpiresAt: timestamppb.New(now.Add(24 * time.Hour)),
	})
	if err != nil || at(soon.GetSecret(), now) != nil ||
		at(soon.GetSecret(), now.Add(25*time.Hour)) != ErrNoKey {
		t.Fatalf("a key that expires tomorrow: %v", err)
	}
}

// Last used is written at most once a minute, however busy the key is.
func TestLastUsed(t *testing.T) {
	h, ada := newKeys(t)
	key := makeKey(t, h, ada, authz.MonitorsRead)
	used := func() time.Time {
		t.Helper()
		list, err := h.ListAPIKeys(ada, &identityv1.ListAPIKeysRequest{})
		if err != nil || len(list.GetKeys()) != 1 {
			t.Fatal(list, err)
		}
		return list.GetKeys()[0].GetLastUsedAt().AsTime()
	}
	if _, err := lookup(h, key.GetSecret()); err != nil {
		t.Fatal(err)
	}
	first := used()
	for range 5 {
		if _, err := lookup(h, key.GetSecret()); err != nil {
			t.Fatal(err)
		}
	}
	if first.IsZero() || !used().Equal(first) {
		t.Fatalf("last used %s, then %s: want one write", first, used())
	}
}
