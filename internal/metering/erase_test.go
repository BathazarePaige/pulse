package metering

import (
	"log/slog"
	"slices"
	"testing"
	"uuid"

	"github.com/dev-marker/pulse/internal/metering/migrations"
	"github.com/dev-marker/pulse/internal/metering/pgmigrations"
	"github.com/dev-marker/pulse/internal/platform/clickhouse/chtest"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
)

// What an organization leaves in metering's Postgres: a period, an
// allowance, and an event.
var seed = []string{
	`INSERT INTO periods (tenant_id, start_at, end_at, changed_at)
		VALUES ($1, now() - interval '1 month', now(), now())`,
	`INSERT INTO allowances (tenant_id, plan_id, checks_included, checks_overage, changed_at)
		VALUES ($1, 'pro', 1000000, true, now())`,
	`INSERT INTO outbox (tenant_id, type, payload, published_at) VALUES ($1, 'test', '\x00', now())`,
}

// Every table in both stores: Postgres, and ClickHouse, found the same way,
// by a tenant_id column.
func TestEveryTenantTableIsErased(t *testing.T) {
	db := pgtest.Open(t, "metering", pgmigrations.FS)
	conn := chtest.Open(t, "metering", migrations.FS)
	erasuretest.Covers(t, db, erasing)
	rows, err := conn.Query(t.Context(), `SELECT table FROM system.columns
		WHERE database = 'pulse' AND name = 'tenant_id' AND table NOT LIKE '%_mv'`)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		found = append(found, table)
	}
	slices.Sort(found)
	if want := slices.Sorted(slices.Values(Analytics)); !slices.Equal(found, want) {
		t.Fatalf("ClickHouse tables with a tenant: %v, and Erase knows %v", found, want)
	}

	acme, globex := uuid.NewV7(), uuid.NewV7()
	store := NewStore(conn, slog.New(slog.DiscardHandler))
	for _, org := range []uuid.UUID{acme, globex} {
		erasuretest.Seed(t, db, org, seed...)
		if err := store.Record(t.Context(), used(t, org, "checks", 30)); err != nil {
			t.Fatal(err)
		}
	}
	before := erasuretest.Count(t, db, globex)
	steps := NewSteps(db, store, nil)
	for range 2 {
		r, err := steps.Erase(t.Context(), acme)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("removed %v", r.Rows)
	}
	erasuretest.Erased(t, db, erasing, acme, globex, before)
	if n := total(t, store, acme, "checks"); n != 0 {
		t.Errorf("Acme still used %d checks", n)
	}
	if n := total(t, store, globex, "checks"); n != 30 {
		t.Errorf("Globex used %d checks, not 30", n)
	}
}
