package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/monitor/migrations"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/events/natstest"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/retention"
	"github.com/dev-marker/pulse/internal/platform/telemetry/telemetrytest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// owner is monitor's database as the role that owns its tables.
func owner(t *testing.T) *pgxpool.Pool {
	t.Helper()
	cfg, err := config.Load("monitor", "", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	db, err := postgres.Open(t.Context(), cfg.MigrateURL, "monitor-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// stored adds a monitor for org, and n checks of it, a second apart up to now.
func stored(t *testing.T, db *pgxpool.Pool, org uuid.UUID, n int) {
	t.Helper()
	err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `WITH m AS (
				INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds)
				VALUES ($1, 'shop', 'https://shop.acme.test', 60, 10) RETURNING id)
			INSERT INTO check_results (tenant_id, monitor_id, started_at, due_at, up)
			SELECT $1, id, now() - s * interval '1 second', now() - s * interval '1 second', true
			FROM m, generate_series(1, $2) AS s`, org, n)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A shipment sends every check once, in batches. One that was sent, but
// whose place wasn't saved before a crash, is sent again exactly as it was,
// with the same ID: the stream drops it for two minutes, and analytics after.
func TestShipmentSendsEveryCheckOnce(t *testing.T) {
	db, own, bus := pgtest.Open(t, "monitor", migrations.FS), owner(t), natstest.Connect(t)
	org, name := uuid.NewV7(), "test-"+uuid.NewV7().String()
	// The shipment starts just before the checks: an ID from Postgres's clock, which makes theirs.
	var after uuid.UUID
	if err := own.QueryRow(t.Context(), "SELECT uuidv7()").Scan(&after); err != nil {
		t.Fatal(err)
	}
	stored(t, db, org, 2*Batch+1)
	if _, err := own.Exec(t.Context(), "INSERT INTO shipping (name, after, until) VALUES ($1, $2, uuidv7())",
		name, after); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { own.Exec(t.Context(), "DELETE FROM shipping WHERE name = $1", name) })

	heard := make(chan events.Event, 100)
	since := time.Now().Add(-time.Minute) // the stream's clock is another computer's
	go bus.WatchSince(t.Context(), events.ChecksRecorded, since, func(e events.Event) { heard <- e })
	ship := NewShipper(db, bus, slog.New(slog.DiscardHandler))
	place := func() (after uuid.UUID) {
		err := own.QueryRow(t.Context(), "SELECT after FROM shipping WHERE name = $1", name).Scan(&after)
		if err != nil {
			t.Fatal(err)
		}
		return after
	}
	if n, err := ship.Ship(t.Context(), name); n != Batch || err != nil {
		t.Fatalf("the first batch: %d checks, %v", n, err)
	}
	first := place()
	// The crash: the batch went out, and the place went back to before it.
	if _, err := own.Exec(t.Context(), "UPDATE shipping SET upto = after, after = $2 WHERE name = $1",
		name, after); err != nil {
		t.Fatal(err)
	}
	if n, err := ship.Ship(t.Context(), name); n != Batch || err != nil || place() != first {
		t.Fatalf("the batch again: %d checks up to %s, %v; want %d up to %s", n, place(), err, Batch, first)
	}
	for {
		n, err := ship.Ship(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}

	seen := map[string]int{}            // how many batches each check came in
	batches := map[uuid.UUID][]string{} // the checks of each batch, by its ID
	for len(batches) < 3 {
		select {
		case e := <-heard:
			var b monitorv1.CheckBatch
			if err := proto.Unmarshal(e.Payload, &b); err != nil || b.GetShipment() != name {
				continue
			}
			var ids []string
			for _, c := range b.GetChecks() {
				ids = append(ids, c.GetId())
			}
			if _, ok := batches[e.ID]; ok {
				t.Errorf("batch %s was stored twice", e.ID)
			}
			batches[e.ID] = ids
			for _, id := range ids {
				seen[id]++
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("heard %d batches, want 3", len(batches))
		}
	}
	if len(seen) != 2*Batch+1 {
		t.Fatalf("%d checks were shipped, want %d", len(seen), 2*Batch+1)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("check %s was in %d batches", id, n)
		}
	}
}

// A new check lands in today's partition. A day more than a week old goes
// whole, and nothing newer does.
func TestOldDaysGoWhole(t *testing.T) {
	db, own := pgtest.Open(t, "monitor", migrations.FS), owner(t)
	org := uuid.NewV7()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	old := today.AddDate(0, 0, -10)
	part := "check_results_" + old.Format("20060102")
	_, err := own.Exec(t.Context(), fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s PARTITION OF check_results FOR VALUES FROM ('%s') TO ('%s')",
		part, old.Format(time.DateOnly), old.AddDate(0, 0, 1).Format(time.DateOnly)))
	if err != nil {
		t.Fatal(err)
	}
	stored(t, db, org, 1)
	err = tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		const add = `INSERT INTO check_results (tenant_id, monitor_id, started_at, due_at, up)
			SELECT tenant_id, id, $2, $2, true FROM monitors WHERE tenant_id = $1`
		_, err := tx.Exec(t.Context(), add, org, old.Add(time.Hour))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	where := func() []string {
		var parts []string
		err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
			const where = "SELECT tableoid::regclass::text FROM check_results ORDER BY due_at"
			rows, _ := tx.Query(t.Context(), where)
			var err error
			parts, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return parts
	}
	newest := "check_results_" + time.Now().UTC().Add(-time.Second).Format("20060102")
	if got := where(); fmt.Sprint(got) != fmt.Sprint([]string{part, newest}) {
		t.Fatalf("the checks are in %v, want %s and %s", got, part, newest)
	}

	removed, _, err := retention.Prune(t.Context(), db, Retention)
	if err != nil {
		t.Fatal(err)
	}
	if removed["check_results"] < 1 {
		t.Errorf("pruned %d checks, want the old day's", removed["check_results"])
	}
	if got := where(); fmt.Sprint(got) != fmt.Sprint([]string{newest}) {
		t.Errorf("the checks are in %v after pruning, want only %s", got, newest)
	}
}

// The lag gauge says how old the newest check shipped to analytics is, from
// the shipment's own place: ninety seconds behind reads as ninety.
func TestShipmentLag(t *testing.T) {
	db, own := pgtest.Open(t, "monitor", migrations.FS), owner(t)
	metrics := telemetrytest.Metrics(t)
	var was uuid.UUID
	if err := own.QueryRow(t.Context(), "SELECT after FROM shipping WHERE name = 'live'").Scan(&was); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		own.Exec(context.Background(), "UPDATE shipping SET after = $1 WHERE name = 'live'", was)
	})
	const behind = "UPDATE shipping SET after = uuidv7(interval '-90 seconds') WHERE name = 'live'"
	if _, err := own.Exec(t.Context(), behind); err != nil {
		t.Fatal(err)
	}
	defer NewShipper(db, nil, slog.New(slog.DiscardHandler)).report()()
	if lag := telemetrytest.Gauge(t, metrics, "pulse.shipper.lag"); lag < 90 || lag > 95 {
		t.Fatalf("got a lag of %.1f s, want 90", lag)
	}
}
