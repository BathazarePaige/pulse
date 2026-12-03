package notify

import (
	"fmt"
	"testing"
	"uuid"

	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/retention"
	"github.com/dev-marker/pulse/internal/platform/retention/retentiontest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The periods the database enforces are notify's policy, and every column a
// rule dates rows by leads an index.
func TestRetentionIsOneList(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	retentiontest.Matches(t, db, Retention)
	retentiontest.Indexed(t, db, Retention)
}

// aged is n notifications for an organization that are days old, each with
// an inbox item.
func aged(n, days int) string {
	return fmt.Sprintf(`WITH n AS (
		INSERT INTO notifications (id, tenant_id, kind, data, created_at)
		SELECT uuidv7(), $1, 'monitor_down', '{}', now() - interval '%d days' FROM generate_series(1, %d)
		RETURNING id, created_at)
	INSERT INTO inbox (tenant_id, user_id, notification_id, title, body, created_at)
	SELECT $1, uuidv7(), id, 'Shop is down', 'since 23:41', created_at FROM n`, days, n)
}

// counts is how many notifications and inbox items org has.
func counts(t *testing.T, db *pgxpool.Pool, org uuid.UUID) (notifications, inbox int) {
	t.Helper()
	err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		const both = `SELECT (SELECT count(*) FROM notifications WHERE tenant_id = $1),
			(SELECT count(*) FROM inbox WHERE tenant_id = $1)`
		return tx.QueryRow(t.Context(), both, org).Scan(&notifications, &inbox)
	})
	if err != nil {
		t.Fatal(err)
	}
	return notifications, inbox
}

// Only old rows go, from every organization at once, a batch at a time, and
// their inbox items with them. New rows stay, whoever's they are.
func TestPruneTakesOnlyOldRows(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	batch := retention.Batch
	retention.Batch = 10
	t.Cleanup(func() { retention.Batch = batch })
	acme, globex := uuid.NewV7(), uuid.NewV7()
	erasuretest.Seed(t, db, acme, aged(35, 100), aged(4, 10))
	erasuretest.Seed(t, db, globex, aged(7, 120), aged(2, 1))
	var n int
	const one = "SELECT prune('notifications', '90 days', 10)"
	if err := db.QueryRow(t.Context(), one).Scan(&n); err != nil || n != 10 {
		t.Fatalf("one batch took %d rows, %v", n, err)
	}
	removed, mine, err := retention.Prune(t.Context(), db, Retention)
	if err != nil || !mine {
		t.Fatalf("prune: %v, %v", mine, err)
	}
	if removed["notifications"] < 32 {
		t.Errorf("removed %d notifications", removed["notifications"])
	}
	for org, want := range map[uuid.UUID]int{acme: 4, globex: 2} {
		if n, inbox := counts(t, db, org); n != want || inbox != want {
			t.Errorf("left %d notifications and %d inbox items, want %d", n, inbox, want)
		}
	}
}

// One copy of a service prunes at a time: another one asks, and does nothing.
func TestOneCopyPrunesAtATime(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	conn, err := db.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(t.Context(), "SELECT pg_advisory_lock(hashtext('retention'))"); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(t.Context(), "SELECT pg_advisory_unlock(hashtext('retention'))")
	removed, mine, err := retention.Prune(t.Context(), db, Retention)
	if mine || err != nil || removed != nil {
		t.Fatalf("a second copy pruned: %v, %v, %v", removed, mine, err)
	}
}

// The way across tenants does one thing: it deletes old rows of a table
// that has a rule. Not another table, not sooner than its rule, and the
// service still can't change a rule, or reach another tenant's rows itself.
func TestPruneCantDoAnythingElse(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	refused := map[string]string{
		"a table with no rule":    "SELECT prune('webhook_endpoints', '1 day', 10)",
		"sooner than its rule":    "SELECT prune('notifications', '1 day', 10)",
		"a rule changed":          "UPDATE retention SET keep = '1 second'",
		"a rule added":            "INSERT INTO retention VALUES ('members', 'changed_at', '1 second')",
		"across tenants, by hand": "DELETE FROM notifications",
		"the role, by name":       "SET ROLE notify_pruner",
	}
	for what, sql := range refused {
		if _, err := db.Exec(t.Context(), sql); err == nil {
			t.Errorf("%s: allowed", what)
		}
	}
}
