package analytics

import (
	"slices"
	"testing"
	"uuid"
)

// Every table of analytics with an organization's rows in it is erased, and
// erasing one organization leaves every other alone.
func TestEveryTableIsErased(t *testing.T) {
	s := newStore(t)
	rows, err := s.conn.Query(t.Context(), `SELECT table FROM system.columns
		WHERE database = 'analytics' AND name = 'tenant_id' AND table IN (SELECT name FROM system.tables
			WHERE database = 'analytics' AND engine LIKE '%MergeTree') AND table NOT IN ?`, Kept)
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
	if want := slices.Sorted(slices.Values(Tables)); !slices.Equal(found, want) {
		t.Fatalf("tables with a tenant: %v, and Erase knows %v", found, want)
	}

	acme, globex := uuid.NewV7(), uuid.NewV7()
	for _, org := range []uuid.UUID{acme, globex} {
		record(t, s, checked(org, uuid.NewV7(), 50, steady, always))
	}
	steps := NewSteps(s, nil, Links{})
	for range 2 {
		r, err := steps.Erase(t.Context(), acme)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("removed %v", r.Rows)
	}
	if got := counted(t, s, acme); got != [3]uint64{} {
		t.Errorf("Acme still has %v", got)
	}
	if got := counted(t, s, globex); got != [3]uint64{50, 50, 50} {
		t.Errorf("Globex has %v, want 50 each", got)
	}
}
