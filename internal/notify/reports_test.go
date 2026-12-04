package notify

import (
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// The weekly report goes to everybody on the team, once, by email and in
// the inbox, except to whoever turned reports off: Grace, by email.
func TestWeeklyReportHonoursPreferences(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, _, grace := acme(t, db)
	err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		const off = `INSERT INTO preferences (tenant_id, user_id, topic, channel, enabled)
			VALUES ($1, $2, 'reports', 'email', false)`
		_, err := tx.Exec(t.Context(), off, org, grace)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	week := tenancy.Week{Org: org, From: time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)}
	steps := NewSteps(db, nil)
	for range 2 {
		if err := steps.MailWeek(t.Context(), week); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"ada email", "ada inbox", "grace inbox"}
	if got := deliveries(t, db, org, WeeklyReport); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v, once", got, want)
	}
}
