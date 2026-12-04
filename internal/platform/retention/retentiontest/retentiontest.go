// Package retentiontest checks a service's retention policy against its real
// database: the periods the database enforces are the policy's, and every
// column a rule dates rows by leads an index.
package retentiontest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/platform/retention"
)

// Matches fails when the database's retention table says anything other than
// the policy: the list a customer reads and the one prune enforces are one list.
func Matches(t testing.TB, db *pgxpool.Pool, p retention.Policy) {
	t.Helper()
	rows, err := db.Query(t.Context(), "SELECT table_name, column_name, keep FROM retention")
	if err != nil {
		t.Fatal(err)
	}
	stored := map[string]retention.Rule{}
	for rows.Next() {
		var r retention.Rule
		if err := rows.Scan(&r.Table, &r.Column, &r.Keep); err != nil {
			t.Fatal(err)
		}
		stored[r.Table] = r
	}
	for _, want := range p.Rules {
		got, ok := stored[want.Table]
		switch {
		case !ok:
			t.Errorf("%s: the database has no rule for %s", p.Service, want.Table)
		case got.Column != want.Column || got.Keep != want.Keep:
			t.Errorf("%s: the database keeps %s by %s for %s, and the policy by %s for %s", p.Service,
				want.Table, got.Column, got.Keep, want.Column, want.Keep)
		}
		delete(stored, want.Table)
	}
	for table := range stored {
		t.Errorf("%s: the database has a rule for %s, and the policy doesn't", p.Service, table)
	}
}

// Indexed fails for every rule whose column doesn't lead an index: without
// one, every batch reads the whole table to find its old rows.
func Indexed(t testing.TB, db *pgxpool.Pool, p retention.Policy) {
	t.Helper()
	const lead = `SELECT EXISTS (
		SELECT 1 FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
		WHERE i.indrelid = $1::regclass AND a.attname = $2 AND i.indisvalid)`
	for _, r := range p.Rules {
		if r.Whole {
			continue // a partition is found by its bounds, not by an index
		}
		var ok bool
		if err := db.QueryRow(t.Context(), lead, r.Table, r.Column).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Errorf("%s: no index starts with %s.%s", p.Service, r.Table, r.Column)
		}
	}
}
