package metering

import (
	"errors"
	"log/slog"
	"testing"
	"time"
	"uuid"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"google.golang.org/protobuf/proto"

	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/internal/metering/migrations"
	"github.com/dev-marker/pulse/internal/platform/clickhouse/chtest"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/usage"
)

// unknownSetting is ClickHouse's code for a setting the query never sent.
const unknownSetting = 115

func newStore(t *testing.T) *Store {
	return NewStore(chtest.Open(t, "metering", migrations.FS), slog.New(slog.DiscardHandler))
}

// used returns n usage events of one meter for org, an hour apart, ending now.
func used(t *testing.T, org uuid.UUID, meter string, n int) []events.Event {
	t.Helper()
	payload, err := proto.Marshal(&meteringv1.Usage{Meter: meter, Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	var batch []events.Event
	for i := range n {
		batch = append(batch, events.Event{
			ID: uuid.NewV7(), Type: events.MonitorUsage, Tenant: org,
			Time: time.Now().UTC().Add(-time.Duration(i) * time.Hour), Payload: payload,
		})
	}
	return batch
}

// total is what org used of meter over the last two days, as the API says it.
func total(t *testing.T, s *Store, org uuid.UUID, meter string) int64 {
	t.Helper()
	now := time.Now().UTC()
	meters, err := s.Usage(tenant.With(t.Context(), org), now.Add(-48*time.Hour), now.Add(time.Hour),
		meteringv1.Grain_GRAIN_DAY)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range meters {
		if m.GetMeter() == meter {
			return m.GetTotal()
		}
	}
	return 0
}

// A batch that comes again, whole or mixed in with new events, is counted
// once, in the events and in the hourly totals.
func TestCountedOnce(t *testing.T) {
	s := newStore(t)
	org := uuid.NewV7()
	first, later := used(t, org, usage.Checks, 30), used(t, org, usage.Checks, 10)
	for _, batch := range [][]events.Event{first, first, append(first[10:], later...)} {
		if err := s.Record(t.Context(), batch); err != nil {
			t.Fatal(err)
		}
	}
	var stored uint64
	const raw = "SELECT count() FROM usage_events WHERE tenant_id = ?"
	if err := s.conn.QueryRow(t.Context(), raw, org.String()).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if got := total(t, s, org, usage.Checks); stored != 40 || got != 40 {
		t.Fatalf("%d events stored, %d in the totals: want 40 and 40", stored, got)
	}
}

// Every unit in the events is in the hourly totals: the trigger adds up the
// same rows the table keeps.
func TestRollupEqualsEvents(t *testing.T) {
	s := newStore(t)
	org := uuid.NewV7()
	batch := append(used(t, org, usage.Checks, 37), used(t, org, usage.Emails, 3)...)
	if err := s.Record(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	for meter, want := range map[string]int64{usage.Checks: 37, usage.Emails: 3} {
		if got := total(t, s, org, meter); got != want {
			t.Errorf("%s: the totals say %d, and %d were used", meter, got, want)
		}
	}
}

// An organization sees its own usage, and nothing of anybody else's: not
// through the store, and not around it.
func TestNoLeak(t *testing.T) {
	s := newStore(t)
	a, b := uuid.NewV7(), uuid.NewV7()
	both := append(used(t, a, usage.Checks, 3), used(t, b, usage.Checks, 5)...)
	if err := s.Record(t.Context(), both); err != nil {
		t.Fatal(err)
	}
	if got := total(t, s, a, usage.Checks); got != 3 {
		t.Fatalf("a sees %d checks, and it used 3", got)
	}
	t.Run("no tenant at all", func(t *testing.T) {
		_, err := s.Usage(t.Context(), time.Now().Add(-time.Hour), time.Now(), meteringv1.Grain_GRAIN_DAY)
		if !errors.Is(err, tenant.ErrNoTenant) {
			t.Fatalf("the helper ran without a tenant: %v", err)
		}
	})
	t.Run("ask for b by name", func(t *testing.T) {
		var n uint64
		rows, err := s.query(tenant.With(t.Context(), a),
			"SELECT count() FROM usage_hourly WHERE tenant_id = ?", b.String())
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		if rows.Next() && rows.Scan(&n) == nil && n != 0 {
			t.Fatalf("a read %d of b's rows", n)
		}
	})
	t.Run("around the helper", func(t *testing.T) {
		// Straight on the connection, with no setting: ClickHouse itself refuses.
		var n uint64
		err := s.conn.QueryRow(t.Context(), "SELECT count() FROM usage_hourly").Scan(&n)
		if ex := new(ch.Exception); !errors.As(err, &ex) || ex.Code != unknownSetting {
			t.Fatalf("got %d rows and %v, want ClickHouse to refuse: no tenant", n, err)
		}
	})
}
