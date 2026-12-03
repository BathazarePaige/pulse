package monitor

import (
	"context"
	"fmt"
	"testing"
	"uuid"

	"go.temporal.io/sdk/testsuite"

	"github.com/dev-marker/pulse/internal/monitor/migrations"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/export"
	"github.com/dev-marker/pulse/internal/platform/export/exporttest"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Every table with an organization's rows is in the copy, or left out with a
// reason. The copy has every one of Acme's rows, once, and none of Globex's.
func TestEveryTenantTableIsExported(t *testing.T) {
	db := pgtest.Open(t, "monitor", migrations.FS)
	exporttest.Covers(t, db, exporting)
	acme, _ := seeded(t, db), seeded(t, db) // and Globex, whose rows must stay out
	store, _ := files.NewLocal(t.TempDir())
	x := tenancy.Export{ID: uuid.NewV7(), Org: acme, Dir: "exports/" + acme.String()}
	part, err := NewSteps(NewStore(db), store).Export(t.Context(), x)
	if err != nil {
		t.Fatal(err)
	}
	rows := exporttest.Rows(t, store, part)
	want := map[string]int{x.Dir + "/monitor/monitors.001.jsonl.gz": 1,
		x.Dir + "/monitor/check_results.001.jsonl.gz": 1001}
	for name, n := range want {
		if len(rows[name]) != n {
			t.Errorf("%s has %d rows, not %d", name, len(rows[name]), n)
		}
	}
	ids := map[any]bool{}
	for _, file := range rows {
		for _, row := range file {
			if row["tenant_id"] != acme.String() || ids[row["id"]] {
				t.Fatalf("a row that isn't Acme's, or that's in twice: %v", row)
			}
			ids[row["id"]] = true
		}
	}
}

// A big table goes a page at a time, into files of at most Part rows, and
// every row is in exactly one of them, in order.
func TestExportGoesAPageAtATime(t *testing.T) {
	db := pgtest.Open(t, "monitor", migrations.FS)
	small(t, 10, 300)
	acme := seeded(t, db)
	store, _ := files.NewLocal(t.TempDir())
	part, err := NewSteps(NewStore(db), store).Export(t.Context(), tenancy.Export{Org: acme, Dir: "x"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range part.Files {
		got = append(got, fmt.Sprintf("%s %d", f.Name, f.Rows))
	}
	want := []string{"x/monitor/monitors.001.jsonl.gz 1", "x/monitor/check_results.001.jsonl.gz 300",
		"x/monitor/check_results.002.jsonl.gz 300", "x/monitor/check_results.003.jsonl.gz 300",
		"x/monitor/check_results.004.jsonl.gz 101"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	last := ""
	for _, row := range exporttest.Rows(t, store, part)["x/monitor/check_results.002.jsonl.gz"] {
		if id := row["id"].(string); id <= last {
			t.Fatalf("%s came after %s", id, last)
		} else {
			last = id
		}
	}
}

// A step that's tried again carries on from its heartbeat: the files it
// finished stay as they are, and the next one starts after the last row.
func TestExportCarriesOnFromItsHeartbeat(t *testing.T) {
	db := pgtest.Open(t, "monitor", migrations.FS)
	small(t, 10, 300)
	acme := seeded(t, db)
	store, _ := files.NewLocal(t.TempDir())
	steps := NewSteps(NewStore(db), store)
	first, err := steps.Export(t.Context(), tenancy.Export{Org: acme, Dir: "first"})
	if err != nil {
		t.Fatal(err)
	}
	// The first try finished the monitors and two files of checks, then died.
	rows := exporttest.Rows(t, store, first)
	done := rows["first/monitor/check_results.002.jsonl.gz"]
	after, _ := uuid.Parse(done[len(done)-1]["id"].(string))
	var env testsuite.WorkflowTestSuite
	act := env.NewTestActivityEnvironment()
	act.RegisterActivity(steps.Export)
	act.SetHeartbeatDetails(export.Progress{Files: first.Files[:3], Table: 1, Part: 2, After: after})
	value, err := act.ExecuteActivity(steps.Export, tenancy.Export{Org: acme, Dir: "second"})
	if err != nil {
		t.Fatal(err)
	}
	var again tenancy.Part
	if err := value.Get(&again); err != nil {
		t.Fatal(err)
	}
	if len(again.Files) != 5 || again.Files[2] != first.Files[2] {
		t.Fatalf("the second try's files: %v", again.Files)
	}
	for i, f := range again.Files[3:] {
		if want := fmt.Sprintf("second/monitor/check_results.%03d.jsonl.gz", i+3); f.Name != want {
			t.Errorf("%s, want %s", f.Name, want)
		}
		if f.Rows != first.Files[3+i].Rows || f.SHA256 == "" {
			t.Errorf("%s has %d rows, and the first try's had %d", f.Name, f.Rows, first.Files[3+i].Rows)
		}
	}
}

// seeded is a new organization with what erasing's test gives one, erased
// again when the test is over, so no turn of its waits on the schedule.
func seeded(t *testing.T, db *pgxpool.Pool) uuid.UUID {
	org := uuid.NewV7()
	erasuretest.Seed(t, db, org, seed...)
	t.Cleanup(func() { NewSteps(NewStore(db), nil).Erase(context.Background(), org) })
	return org
}

// small makes pages and files small for one test, so a thousand rows take
// several of each.
func small(t *testing.T, page, part int) {
	was := [2]int{export.Page, export.Part}
	export.Page, export.Part = page, part
	t.Cleanup(func() { export.Page, export.Part = was[0], was[1] })
}
