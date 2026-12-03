package entitlements

import (
	"testing"
	"uuid"

	"github.com/dev-marker/pulse/internal/entitlements/migrations"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
)

// What an organization leaves in entitlements: its copy of the
// subscription, an override, and an event.
var seed = []string{
	`INSERT INTO subscriptions (tenant_id, plan_id, status, changed_at) VALUES ($1, 'pro', 'active', now())`,
	`INSERT INTO overrides (tenant_id, key, value, reason, granted_by, expires_at)
		VALUES ($1, 'monitors', 80, 'a deal', 'ops@pulse.test', now() + interval '1 day')`,
	`INSERT INTO outbox (tenant_id, type, payload, published_at) VALUES ($1, 'test', '\x00', now())`,
}

func TestEveryTenantTableIsErased(t *testing.T) {
	db := pgtest.Open(t, "entitlements", migrations.FS)
	erasuretest.Covers(t, db, erasing)
	acme, globex := uuid.NewV7(), uuid.NewV7()
	erasuretest.Seed(t, db, acme, seed...)
	erasuretest.Seed(t, db, globex, seed...)
	before := erasuretest.Count(t, db, globex)
	steps := NewSteps(NewStore(db), nil)
	for range 2 {
		if _, err := steps.Erase(t.Context(), acme); err != nil {
			t.Fatal(err)
		}
	}
	erasuretest.Erased(t, db, erasing, acme, globex, before)
}
