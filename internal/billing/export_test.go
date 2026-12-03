package billing

import (
	"testing"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/billing/migrations"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/export/exporttest"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

var _ = time.Hour

// Every table with an organization's rows is in billing's part of a copy, or
// left out with a reason, and the part holds Acme's rows, and no secret.
func TestEveryTenantTableIsExported(t *testing.T) {
	db := pgtest.Open(t, "billing", migrations.FS)
	exporttest.Covers(t, db, exporting)
	acme, globex := uuid.NewV7(), uuid.NewV7()
	erasuretest.Seed(t, db, acme, seed...)
	erasuretest.Seed(t, db, globex, seed...)
	store, _ := files.NewLocal(t.TempDir())
	steps := NewSteps(NewStore(db, time.Hour, 0), nil, store)
	part, err := steps.Export(t.Context(), tenancy.Export{Org: acme, Dir: "x"})
	if err != nil {
		t.Fatal(err)
	}
	exporttest.Only(t, exporttest.Rows(t, store, part), acme)
}
