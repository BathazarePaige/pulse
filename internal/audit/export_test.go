package audit

import (
	"encoding/json"
	"testing"

	"github.com/dev-marker/pulse/internal/audit/chain"
	"github.com/dev-marker/pulse/internal/platform/export/exporttest"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// Audit's part of a copy is the whole trail, in the export's own format: it
// walks clean from the first entry to the last, and it's nobody else's.
func TestTrailIsExportedWhole(t *testing.T) {
	s := newStore(t)
	exporttest.Covers(t, s.db, exporting)
	acme, _ := withTrail(t, s, 250), withTrail(t, s, 3)
	org := tenantOf(acme)
	store, _ := files.NewLocal(t.TempDir())
	part, err := NewSteps(s, store).Export(t.Context(), tenancy.Export{Org: org, Dir: "x"})
	if err != nil {
		t.Fatal(err)
	}
	walk := chain.NewWalk()
	for _, line := range exporttest.Lines(t, store, part.Files[0].Name) {
		var l chain.Link
		if err := json.Unmarshal(line, &l); err != nil {
			t.Fatal(err)
		}
		if l.Seq == 0 {
			continue // the checkpoint at the end
		}
		if err := walk.Next(l); err != nil {
			t.Fatal(err)
		}
	}
	if seq, _ := walk.Head(); seq != 250 {
		t.Fatalf("the trail walks to %d, not 250", seq)
	}
}
