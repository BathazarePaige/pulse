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
	"github.com/dev-marker/pulse/internal/platform/export/exporttest"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// Every table in both stores is in metering's part of a copy, or left out
// with a reason: Postgres, and ClickHouse, found the same way. The usage in
// the copy is Acme's, every check of it, an hour at a time.
func TestEveryTenantTableIsExported(t *testing.T) {
	db := pgtest.Open(t, "metering", pgmigrations.FS)
	conn := chtest.Open(t, "metering", migrations.FS)
	exporttest.Covers(t, db, exporting)
	rows, err := conn.Query(t.Context(), `SELECT DISTINCT table FROM system.columns
		WHERE database = 'pulse' AND name = 'tenant_id' AND table NOT LIKE '%_mv'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		if _, left := exporting.Left[table]; !left && !slices.Contains(Exported, table) {
			t.Errorf("%s holds an organization's rows: the copy neither has it nor leaves it out", table)
		}
	}
	acme, globex := uuid.NewV7(), uuid.NewV7()
	store := NewStore(conn, slog.New(slog.DiscardHandler))
	for _, org := range []uuid.UUID{acme, globex} {
		erasuretest.Seed(t, db, org, seed...)
		if err := store.Record(t.Context(), used(t, org, "checks", 30)); err != nil {
			t.Fatal(err)
		}
	}
	copies, _ := files.NewLocal(t.TempDir())
	part, err := NewSteps(db, store, copies).Export(t.Context(), tenancy.Export{Org: acme, Dir: "x"})
	if err != nil {
		t.Fatal(err)
	}
	got := exporttest.Rows(t, copies, part)
	exporttest.Only(t, got, acme)
	var checks float64
	for _, row := range got["x/metering/usage_hourly.001.jsonl.gz"] {
		checks += row["quantity"].(float64)
	}
	if checks != 30 || len(got["x/metering/periods.001.jsonl.gz"]) != 1 {
		t.Fatalf("%v checks, and %d periods", checks, len(got["x/metering/periods.001.jsonl.gz"]))
	}
}
