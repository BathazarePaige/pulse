// Package erasuretest checks a service's erasure against its real database:
// that its plan names every table that holds an organization's rows, and
// that running it leaves none of them, and takes nothing of anybody else's.
package erasuretest

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/platform/erasure"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Tables finds every table in db that holds an organization's rows, the
// mechanical way: each one with a tenant_id or an organization_id column. A
// partition is part of its table, and isn't one of its own.
func Tables(t testing.TB, db *pgxpool.Pool) map[string]string {
	t.Helper()
	const find = `SELECT c.table_name, c.column_name FROM information_schema.columns c
		JOIN information_schema.tables t USING (table_schema, table_name)
		WHERE c.table_schema = 'public' AND t.table_type = 'BASE TABLE'
			AND c.column_name IN ('tenant_id', 'organization_id')
			AND NOT (SELECT relispartition FROM pg_class WHERE oid = quote_ident(c.table_name)::regclass)`
	rows, _ := db.Query(t.Context(), find)
	found := map[string]string{}
	var table, column string
	_, err := pgx.ForEachRow(rows, []any{&table, &column}, func() error {
		found[table] = column
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// Covers fails for every such table the plan neither deletes from nor
// keeps: a new table nobody added to the plan fails the build.
func Covers(t testing.TB, db *pgxpool.Pool, p erasure.Plan) {
	t.Helper()
	named := map[string]bool{"outbox": true} // every plan's Delete takes the outbox
	for _, entry := range p.Tables {
		table, _, _ := strings.Cut(entry, ".")
		named[table] = true
	}
	for table := range p.Kept {
		named[table] = true
	}
	for _, table := range slices.Sorted(maps.Keys(Tables(t, db))) {
		if !named[table] {
			t.Errorf("%s holds an organization's rows: %s neither deletes nor keeps it", table, p.Step.Name)
		}
	}
}

// Seed runs each statement as org, with org's ID as $1.
func Seed(t testing.TB, db *pgxpool.Pool, org uuid.UUID, statements ...string) {
	t.Helper()
	err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		for _, sql := range statements {
			if _, err := tx.Exec(t.Context(), sql, org); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Count is how many rows org has in every table that holds its rows.
func Count(t testing.TB, db *pgxpool.Pool, org uuid.UUID) map[string]int64 {
	t.Helper()
	counts := map[string]int64{}
	err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		for table, column := range Tables(t, db) {
			var n int64
			sql := "SELECT count(*) FROM " + pgx.Identifier{table}.Sanitize() +
				" WHERE " + pgx.Identifier{column}.Sanitize() + " = $1"
			if err := tx.QueryRow(t.Context(), sql, org).Scan(&n); err != nil {
				return err
			}
			counts[table] = n
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return counts
}

// Erased fails if org has a row left in any table the plan doesn't keep, or
// if other's rows aren't what they were before.
func Erased(t testing.TB, db *pgxpool.Pool, p erasure.Plan, org, other uuid.UUID, before map[string]int64) {
	t.Helper()
	for table, n := range Count(t, db, org) {
		if _, kept := p.Kept[table]; n > 0 && !kept {
			t.Errorf("%s still has %d of the erased organization's rows", table, n)
		}
	}
	after := Count(t, db, other)
	for table, n := range before {
		if after[table] != n {
			t.Errorf("%s had %d of another organization's rows, and has %d", table, n, after[table])
		}
	}
}
