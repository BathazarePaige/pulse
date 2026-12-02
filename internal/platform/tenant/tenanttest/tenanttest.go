// Package tenanttest proves that a table keeps tenants apart, against a real Postgres.
// Every service that stores tenant data runs it on every one of its tenant tables.
package tenanttest

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// NoLeak gives tenants a and b a row each in table, and then a tries every way to reach
// b's row. insert is an INSERT that takes the tenant's ID as $1 and returns the new row's id.
func NoLeak(t *testing.T, db *pgxpool.Pool, table, insert string, a, b uuid.UUID) {
	t.Helper()
	ctx := t.Context()
	asA, asB := tenant.With(ctx, a), tenant.With(ctx, b)
	tbl := pgx.Identifier{table}.Sanitize()

	// rows runs one statement as a tenant, and returns how many rows it read or changed.
	rows := func(ctx context.Context, query string, args ...any) (n int64, err error) {
		err = tenant.InTx(ctx, db, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, query, args...)
			n = tag.RowsAffected()
			return err
		})
		return n, err
	}
	var rowA, rowB uuid.UUID
	for _, row := range []struct {
		ctx context.Context
		id  *uuid.UUID
	}{{asA, &rowA}, {asB, &rowB}} {
		err := tenant.InTx(row.ctx, db, func(tx pgx.Tx) error {
			id, _ := tenant.From(row.ctx)
			return tx.QueryRow(row.ctx, insert, id).Scan(row.id)
		})
		if err != nil {
			t.Fatalf("a tenant can't insert its own row into %s: %v", table, err)
		}
	}

	// Nothing a does may touch a single row of b's.
	blocked := []struct {
		name, query string
		arg         any
	}{
		{"read b's row by its ID", "SELECT 1 FROM " + tbl + " WHERE id = $1", rowB},
		{"read b's rows by tenant", "SELECT 1 FROM " + tbl + " WHERE tenant_id = $1", b},
		{"read every row and find b's", "SELECT 1 FROM " + tbl + " WHERE tenant_id <> $1", a},
		{"update b's row", "UPDATE " + tbl + " SET tenant_id = tenant_id WHERE id = $1", rowB},
		{"delete b's row", "DELETE FROM " + tbl + " WHERE id = $1", rowB},
	}
	for _, tt := range blocked {
		t.Run(tt.name, func(t *testing.T) {
			// A statement the role may not run at all reaches nothing either.
			n, err := rows(asA, tt.query, tt.arg)
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "42501" {
				return
			}
			if err != nil || n != 0 {
				t.Fatalf("tenant a reached %d rows of tenant b's (err: %v)", n, err)
			}
		})
	}

	// Writing a row into b must be refused, with Postgres's code for a broken row policy.
	refused := []struct {
		name, query string
		args        []any
	}{
		{"insert a row for b", insert, []any{b}},
		{"move its own row to b", "UPDATE " + tbl + " SET tenant_id = $1 WHERE id = $2", []any{b, rowA}},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			_, err := rows(asA, tt.query, tt.args...)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
				t.Fatalf("got %v, want the row policy to refuse it", err)
			}
		})
	}

	t.Run("no tenant at all", func(t *testing.T) {
		if _, err := rows(ctx, "SELECT 1 FROM "+tbl); !errors.Is(err, tenant.ErrNoTenant) {
			t.Fatalf("the helper ran without a tenant: %v", err)
		}
		// And around the helper, straight on the pool: Postgres itself must refuse.
		if _, err := db.Exec(ctx, "SELECT 1 FROM "+tbl); err == nil {
			t.Fatal("a query with no tenant set read the table")
		}
	})

	// The wall has a door: each tenant still has exactly its own row.
	for _, own := range []struct {
		ctx context.Context
		id  uuid.UUID
	}{{asA, rowA}, {asB, rowB}} {
		if n, err := rows(own.ctx, "SELECT 1 FROM "+tbl+" WHERE id = $1", own.id); err != nil || n != 1 {
			t.Fatalf("a tenant lost its own row: %d rows, %v", n, err)
		}
	}
}
