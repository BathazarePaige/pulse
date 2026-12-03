package audit

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/platform/erasure"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// audit's plan, as the test sees it: Erase takes the trail through its own
// path, and keeps the record.
var erasing = erasure.Plan{
	Step: tenancy.EraseAudit, Tables: []string{"entries", "checkpoints", "heads"}, Kept: kept,
}

// A trail goes only through its own path, and leaves its record: the last
// entry and the checkpoint that signs it. Another trail is untouched, and an
// entry that comes late for an erased organization joins nothing.
func TestTrailErasedThroughItsPath(t *testing.T) {
	s := newStore(t)
	erasuretest.Covers(t, s.db, erasing)
	acme, globex := withTrail(t, s, 1001), withTrail(t, s, 3)
	org, other := tenantOf(acme), tenantOf(globex)

	// Before its record is kept, nobody can take a trail, not even through the path.
	if _, err := s.db.Exec(t.Context(), "SELECT erase_trail($1, 10)", org); err == nil {
		t.Fatal("a trail was erased with no record kept")
	}
	before := erasuretest.Count(t, s.db, other)
	steps := NewSteps(s, nil)
	for range 2 {
		r, err := steps.Erase(t.Context(), org)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("removed %v", r.Rows)
	}
	erasuretest.Erased(t, s.db, erasing, org, other, before)

	var seq, signed int64
	const record = "SELECT seq, (checkpoint->>'seq')::bigint FROM erased_trails WHERE tenant_id = $1"
	err := s.db.QueryRow(t.Context(), record, org).Scan(&seq, &signed)
	if err != nil || seq != 1001 || signed != 1001 {
		t.Fatalf("the record: entry %d, signed at %d, %v", seq, signed, err)
	}
	late := event(t, org, "monitor.deleted", "ada")
	err = tenant.InTx(acme, s.db, func(tx pgx.Tx) error { return s.Handle(acme, tx, late) })
	if err != nil {
		t.Fatal(err)
	}
	if n := erasuretest.Count(t, s.db, org)["entries"]; n != 0 {
		t.Fatalf("a late entry started a new trail: %d entries", n)
	}
}
