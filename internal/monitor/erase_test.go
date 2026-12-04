package monitor

import (
	"testing"
	"uuid"

	"github.com/dev-marker/pulse/internal/monitor/migrations"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
)

// What an organization leaves in monitor: a monitor on the schedule, a
// thousand and one checks, a key, its standing, its allowance, and an event.
var seed = []string{
	`INSERT INTO monitors (id, tenant_id, name, url, interval_seconds, timeout_seconds)
		VALUES (uuidv7(), $1, 'Checkout', 'https://acme.test/checkout', 60, 10)`,
	`INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
		SELECT id, $1, interval '1 minute', now() FROM monitors WHERE tenant_id = $1`,
	`INSERT INTO check_results (tenant_id, monitor_id, started_at, due_at, up)
		SELECT $1, id, now() - n * interval '1 minute', now() - n * interval '1 minute', true
		FROM monitors, generate_series(1, 1001) AS n WHERE tenant_id = $1`,
	`INSERT INTO idempotency_keys (tenant_id, key, fingerprint) VALUES ($1, 'k1', '\x00')`,
	`INSERT INTO standings (tenant_id, suspended, changed_at) VALUES ($1, false, now())`,
	`INSERT INTO allowances (tenant_id, checks_in_flight, changed_at) VALUES ($1, 24, now())`,
	`INSERT INTO outbox (tenant_id, type, payload, published_at) VALUES ($1, 'test', '\x00', now())`,
}

// Every table with an organization's rows is in the plan, and running it,
// twice, leaves none of Acme's rows and every one of Globex's.
func TestEveryTenantTableIsErased(t *testing.T) {
	db := pgtest.Open(t, "monitor", migrations.FS)
	erasuretest.Covers(t, db, erasing)
	acme, globex := uuid.NewV7(), uuid.NewV7()
	erasuretest.Seed(t, db, acme, seed...)
	erasuretest.Seed(t, db, globex, seed...)
	before := erasuretest.Count(t, db, globex)
	steps := NewSteps(NewStore(db), nil)
	for range 2 {
		r, err := steps.Erase(t.Context(), acme)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("removed %v", r.Rows)
	}
	erasuretest.Erased(t, db, erasing, acme, globex, before)
}
