package hooks

import (
	"errors"
	"strings"
	"testing"
	"uuid"

	webhooksv1 "github.com/dev-marker/pulse/gen/pulse/webhooks/v1"
	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/webhook"
)

// The secret is sealed in its row, and comes back whole through the API.
func TestSecretIsSealed(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	_, ctx := acme(t, db)
	id, secret := addEndpoint(t, ctx, db, "https://hooks.acme.test/pulse")
	stored := query[string](t, ctx, db, "SELECT secret_sealed FROM webhook_endpoints WHERE id = $1", id)
	if !crypt.IsSealed(stored) || strings.Contains(stored, secret) {
		t.Fatalf("stored as %q", stored)
	}
	got, err := NewHandler(db, keys(t), true, 0).GetSecret(ctx, &webhooksv1.GetSecretRequest{Id: id})
	if err != nil || got.GetSecret() != secret {
		t.Fatalf("got %q, %v", got.GetSecret(), err)
	}
}

// A sealed secret copied to another endpoint's row is still a perfect
// ciphertext, and it doesn't open there.
func TestSwappedSecretDoesNotOpen(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	_, ctx := acme(t, db)
	first, _ := addEndpoint(t, ctx, db, "https://hooks.acme.test/one")
	second, _ := addEndpoint(t, ctx, db, "https://hooks.acme.test/two")
	const swap = `UPDATE webhook_endpoints SET secret_sealed = (
		SELECT secret_sealed FROM webhook_endpoints WHERE id = $1) WHERE id = $2 RETURNING 1`
	query[int](t, ctx, db, swap, first, second)
	_, err := NewHandler(db, keys(t), true, 0).GetSecret(ctx, &webhooksv1.GetSecretRequest{Id: second})
	if !errors.Is(err, crypt.ErrSealed) {
		t.Fatalf("got %v, want it refused", err)
	}
}

// After a rotation of the organization's data key, Seal moves every secret
// onto the new one, a batch at a time, and a second run finds nothing to do.
func TestSealMovesToTheNewestKey(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	k := keys(t)
	secrets := map[string]string{}
	for range sealBatch + 5 {
		id, secret := uuid.NewV7(), webhook.NewSecret()
		sealed, err := k.Seal(ctx, secretOf(org, id), secret)
		if err != nil {
			t.Fatal(err)
		}
		const add = `INSERT INTO webhook_endpoints (id, tenant_id, url, secret_sealed)
			VALUES ($1, $2, 'https://hooks.acme.test/' || $1::uuid::text, $3) RETURNING 1`
		query[int](t, ctx, db, add, id, org, sealed)
		secrets[id.String()] = secret
	}
	if _, err := k.Rotate(t.Context(), org); err != nil {
		t.Fatal(err)
	}
	steps := NewSteps(db, k)
	for want := range []int{sealBatch + 5, 0} {
		n, err := steps.Seal(t.Context(), org)
		if err != nil {
			t.Fatal(err)
		}
		if want == 0 && n != sealBatch+5 || want == 1 && n != 0 {
			t.Fatalf("run %d sealed %d", want+1, n)
		}
	}
	old := query[int](t, ctx, db, "SELECT count(*) FROM webhook_endpoints WHERE secret_sealed LIKE 's1:1:%'")
	if old != 0 {
		t.Fatalf("%d secrets still on the old key", old)
	}
	h := NewHandler(db, k, true, 0)
	for id, secret := range secrets {
		got, err := h.GetSecret(ctx, &webhooksv1.GetSecretRequest{Id: id})
		if err != nil || got.GetSecret() != secret {
			t.Fatalf("%s: %v", id, err)
		}
	}
}
