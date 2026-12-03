package metering

import (
	"context"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/internal/metering/db"
	"github.com/dev-marker/pulse/internal/metering/pgmigrations"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/quota"
	"github.com/dev-marker/pulse/internal/platform/redis/redistest"
	"github.com/dev-marker/pulse/internal/platform/usage"
)

// caughtUp is a meter with nothing waiting.
type caughtUp struct{}

func (caughtUp) Waiting(context.Context) (int, error) { return 0, nil }

func newQuotas(t *testing.T) *Quotas {
	pool := pgtest.Open(t, "metering", pgmigrations.FS)
	return NewQuotas(pool, newStore(t), redistest.Open(t), caughtUp{}, time.Second, time.Hour,
		slog.New(slog.DiscardHandler))
}

// news is one event for org, sent at, with msg in it.
func news(t *testing.T, org uuid.UUID, subject string, at time.Time, msg proto.Message) events.Event {
	t.Helper()
	payload, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	return events.Event{ID: uuid.NewV7(), Type: subject, Tenant: org, Time: at, Payload: payload}
}

// handle hands e to a handler, in a transaction of its own.
func handle(t *testing.T, k *Quotas, h events.Handler, e events.Event) {
	t.Helper()
	err := pgx.BeginFunc(t.Context(), k.db, func(tx pgx.Tx) error { return h(t.Context(), tx, e) })
	if err != nil {
		t.Fatal(err)
	}
}

// subscribed is billing's news of org's period, and entitlements' news of
// what it includes, as they'd arrive. It returns the period.
func subscribed(t *testing.T, k *Quotas, org uuid.UUID, start, end time.Time, included int64) db.Period {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = k.db.Exec(ctx, "DELETE FROM periods WHERE tenant_id = $1", org)
		_, _ = k.db.Exec(ctx, "DELETE FROM allowances WHERE tenant_id = $1", org)
		// What a test announced never reaches a relay.
		_, _ = k.db.Exec(ctx, "UPDATE outbox SET published_at = now() WHERE tenant_id = $1", org)
	})
	at := time.Now().UTC()
	handle(t, k, k.Period, news(t, org, events.SubscriptionChanged, at, &billingv1.SubscriptionChanged{
		CurrentPeriodStart: timestamppb.New(start), CurrentPeriodEnd: timestamppb.New(end),
	}))
	handle(t, k, k.Allowance, news(t, org, events.EntitlementsChanged, at, &entitlementsv1.Entitlements{
		Plan:     "starter",
		Limits:   map[string]int64{entitled.ChecksPerPeriod: included},
		Features: map[string]bool{entitled.ChecksOverage: false},
	}))
	return period(t, k, org)
}

// period is our copy of org's one period.
func period(t *testing.T, k *Quotas, org uuid.UUID) db.Period {
	t.Helper()
	var p db.Period
	const one = "SELECT * FROM periods WHERE tenant_id = $1"
	row, err := k.db.Query(t.Context(), one, org)
	if err == nil {
		p, err = pgx.CollectExactlyOneRow(row, pgx.RowToStructByPos[db.Period])
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Billing's news comes twice, and out of order: a trial that ended early,
// then the older word that it lasts two weeks. Our copy keeps the newest
// word, one row for the period, with the allowance it was given.
func TestPeriodsKeepTheNewestWord(t *testing.T) {
	k := newQuotas(t)
	org := uuid.NewV7()
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	p := subscribed(t, k, org, start, start.Add(2*time.Hour), 25000)

	ends := func(end time.Time) *billingv1.SubscriptionChanged {
		return &billingv1.SubscriptionChanged{
			CurrentPeriodStart: timestamppb.New(start), CurrentPeriodEnd: timestamppb.New(end),
		}
	}
	now := time.Now().UTC()
	early := news(t, org, events.SubscriptionChanged, now, ends(start.Add(90*time.Minute)))
	older := news(t, org, events.SubscriptionChanged, now.Add(-time.Minute), ends(start.Add(336*time.Hour)))
	for _, e := range []events.Event{early, early, older} {
		handle(t, k, k.Period, e)
	}
	got := period(t, k, org)
	end, included := start.Add(90*time.Minute), *got.ChecksIncluded
	if got.StartAt != p.StartAt || !got.EndAt.Equal(end) || included != 25000 {
		t.Fatalf("a period to %v of %d checks, want the newest end, and 25000", got.EndAt, included)
	}
}

// However many rounds find a period past 80 percent, it's told once, and once
// more at 100.
func TestAlertsOncePerThreshold(t *testing.T) {
	k := newQuotas(t)
	org := uuid.NewV7()
	start := time.Now().UTC().Add(-time.Hour)
	p := subscribed(t, k, org, start, start.Add(2*time.Hour), 10)
	for _, used := range []int64{5, 8, 8, 9, 10, 12, 12} {
		if err := k.alert(t.Context(), p, used); err != nil {
			t.Fatal(err)
		}
	}
	const sent = "SELECT payload FROM outbox WHERE tenant_id = $1 AND type = $2 ORDER BY id"
	rows, _ := k.db.Query(t.Context(), sent, org, events.QuotaReached)
	payloads, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		t.Fatal(err)
	}
	var told []int32
	for _, payload := range payloads {
		var reached meteringv1.QuotaReached
		if err := proto.Unmarshal(payload, &reached); err != nil {
			t.Fatal(err)
		}
		told = append(told, reached.GetPercent())
	}
	if len(told) != 2 || told[0] != 80 || told[1] != 100 {
		t.Fatalf("told %v, want 80 once and 100 once", told)
	}
}

// A counter that drifted is corrected, and a counter Redis lost comes back:
// what the meter counted, and what was taken since.
func TestReconcileRebuildsTheCounter(t *testing.T) {
	k := newQuotas(t)
	org := uuid.NewV7()
	start := time.Now().UTC().Add(-time.Hour)
	p := subscribed(t, k, org, start, start.Add(2*time.Hour), 100)
	var batch []events.Event
	for i := range 30 { // thirty checks the meter has counted, a minute ago and earlier
		at := time.Now().UTC().Add(-time.Minute - time.Duration(i)*time.Second)
		batch = append(batch, news(t, org, events.MonitorUsage, at,
			&meteringv1.Usage{Meter: usage.Checks, Quantity: 1}))
	}
	if err := k.usage.Record(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	gate, key := quota.New(k.rdb), quota.Key(usage.Checks, org)
	t.Cleanup(func() { k.rdb.Del(context.Background(), key) })
	reconcile := func(want int64) {
		t.Helper()
		if used, err := k.Reconcile(t.Context(), p); err != nil || used != want {
			t.Fatalf("the counter says %d, %v, want %d", used, err, want)
		}
	}
	reconcile(30)
	for range 2 { // two checks taken just now: the meter can't have them yet
		if got, err := gate.Take(t.Context(), org, usage.Checks); err != nil || !got.Taken {
			t.Fatal(got, err)
		}
	}
	k.rdb.HSet(t.Context(), key, "used", 999) // a counter that drifted
	reconcile(32)
	k.rdb.Del(t.Context(), key) // and one that's lost, with the two
	if got, _ := gate.Take(t.Context(), org, usage.Checks); got.Known {
		t.Fatalf("a lost counter answered %+v, want it unknown", got)
	}
	reconcile(30)
}
