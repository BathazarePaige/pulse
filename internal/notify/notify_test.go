package notify

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

var discard = slog.New(slog.DiscardHandler)

// news is one event for org, at a moment, with msg in it.
func news(t *testing.T, org uuid.UUID, subject string, at time.Time, msg proto.Message) events.Event {
	t.Helper()
	payload, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	return events.Event{ID: uuid.NewV7(), Type: subject, Tenant: org, Time: at, Payload: payload}
}

// handle hands e to a consumer called name, the way NATS would, and fails the
// test when the handler does.
func handle(t *testing.T, db *pgxpool.Pool, name string, h events.Handler, e events.Event) {
	t.Helper()
	if _, err := events.NewConsumer(nil, db, name, e.Type, h, discard).Handle(t.Context(), e); err != nil {
		t.Fatal(err)
	}
}

// acme is an organization as notify hears of it: Ada signs up, and Grace
// joins as a member. It returns Acme's ID, and Ada's and Grace's.
func acme(t *testing.T, db *pgxpool.Pool) (org, ada, grace uuid.UUID) {
	t.Helper()
	org, ada, grace = uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
	t.Cleanup(func() {
		// What a test queued is never sent by the next one.
		_, _ = db.Exec(context.Background(), "DELETE FROM sends WHERE tenant_id = $1", org)
	})
	now := time.Now().UTC()
	// Onboarding's first step for notify: the organization, and its owner.
	steps := NewSteps(db, nil)
	acme := tenancy.Org{ID: org, Name: "Acme Inc", Owner: ada, Email: "ada@acme.test"}
	if err := steps.Learn(t.Context(), acme); err != nil {
		t.Fatal(err)
	}
	if err := steps.Welcome(t.Context(), acme); err != nil {
		t.Fatal(err)
	}
	handle(t, db, "notify-members", Member, news(t, org, events.MemberJoined, now,
		&identityv1.Membership{UserId: grace.String(), Email: "grace@acme.test", Role: "member"}))
	return org, ada, grace
}

// deliveries is every delivery org has, as "who channel" pairs, in order.
func deliveries(t *testing.T, db *pgxpool.Pool, org uuid.UUID, kind Kind) []string {
	t.Helper()
	var got []string
	err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		const who = `SELECT split_part(d.address, '@', 1) || ' ' || d.channel
			FROM deliveries d JOIN notifications n ON n.id = d.notification_id
			WHERE d.tenant_id = $1 AND n.kind = $2 ORDER BY 1`
		rows, _ := tx.Query(t.Context(), who, org, kind.Name)
		var err error
		got, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// down is monitor's event that a monitor called name is down, at a moment.
func down(t *testing.T, org uuid.UUID, name string, at time.Time) events.Event {
	return news(t, org, events.MonitorDown, at, &monitorv1.MonitorDown{
		MonitorId: uuid.NewV7().String(), Name: name, Error: "answered 503, and up means a 2xx",
		Since: timestamppb.New(at.Add(-30 * time.Second)), CheckedAt: timestamppb.New(at),
	})
}

// An alert handled twice is one notification, with a delivery for each
// person, on each channel, exactly once.
func TestDeliveriesExistOnce(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, _, _ := acme(t, db)
	e := down(t, org, "shop", time.Now().UTC())
	for range 2 {
		handle(t, db, "notify-uptime", Uptime, e)
	}
	want := []string{"ada email", "ada inbox", "grace email", "grace inbox"}
	if got := deliveries(t, db, org, MonitorDown); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Identity's news comes twice, and out of order: Grace joins, becomes an
// admin, and leaves, and the joining arrives last. Our copy keeps the newest
// word: she's gone, and an alert isn't for her.
func TestMembersKeepTheNewestWord(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, _, grace := acme(t, db)
	at := time.Now().UTC().Add(time.Minute)
	she := func(subject, role string, at time.Time) events.Event {
		return news(t, org, subject, at,
			&identityv1.Membership{UserId: grace.String(), Email: "grace@acme.test", Role: role})
	}
	joined := she(events.MemberJoined, "member", at)
	changed := she(events.MemberChanged, "admin", at.Add(time.Second))
	left := she(events.MemberLeft, "admin", at.Add(2*time.Second))
	for _, e := range []events.Event{left, changed, left, joined, joined} {
		handle(t, db, "notify-members", Member, e)
	}
	handle(t, db, "notify-uptime", Uptime, down(t, org, "shop", time.Now().UTC()))
	if got := deliveries(t, db, org, MonitorDown); !slices.Equal(got, []string{"ada email", "ada inbox"}) {
		t.Fatalf("got %v, want Ada's only", got)
	}
}

// Alerts that come quiet apart go out as one message, for as long as they
// keep coming. One after a quiet spell is a new message.
func TestAlertsGroup(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, _, _ := acme(t, db)
	start := time.Now().UTC()
	for i := range 12 { // one every five seconds
		at := start.Add(time.Duration(i) * 5 * time.Second)
		handle(t, db, "notify-uptime", Uptime, down(t, org, "api", at))
	}
	later := start.Add(55*time.Second + quiet + time.Second)
	handle(t, db, "notify-uptime", Uptime, down(t, org, "blog", later))

	var groups []int
	var closes []time.Time
	err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		const each = `SELECT jsonb_array_length(data->'Monitors'), open_until FROM notifications
			WHERE tenant_id = $1 AND kind = $2 ORDER BY id`
		rows, _ := tx.Query(t.Context(), each, org, MonitorDown.Name)
		var n int
		var until time.Time
		_, err := pgx.ForEachRow(rows, []any{&n, &until}, func() error {
			groups, closes = append(groups, n), append(closes, until)
			return nil
		})
		return err
	})
	if err != nil || !slices.Equal(groups, []int{12, 1}) {
		t.Fatalf("got groups of %v, %v, want 12 and then 1", groups, err)
	}
	if want := start.Add(55*time.Second + quiet); !closes[0].Equal(want) {
		t.Fatalf("the first closes at %v, want quiet after the last alert, %v", closes[0], want)
	}
}

// The longest any alert waits is most, however many keep coming.
func TestAlertsWaitAtMostMost(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, _, _ := acme(t, db)
	start := time.Now().UTC()
	for i := range 20 { // one every ten seconds, for over three minutes
		at := start.Add(time.Duration(i) * 10 * time.Second)
		handle(t, db, "notify-uptime", Uptime, down(t, org, "api", at))
	}
	var groups []int
	err := tenant.InTx(tenant.With(t.Context(), org), db, func(tx pgx.Tx) error {
		const each = `SELECT jsonb_array_length(data->'Monitors') FROM notifications
			WHERE tenant_id = $1 AND kind = $2 ORDER BY id`
		rows, _ := tx.Query(t.Context(), each, org, MonitorDown.Name)
		var err error
		groups, err = pgx.CollectRows(rows, pgx.RowTo[int])
		return err
	})
	if err != nil || !slices.Equal(groups, []int{12, 8}) {
		t.Fatalf("got groups of %v, %v, want 12, two minutes' worth, and then 8", groups, err)
	}
}

// An email can't be unsent, so a step that runs twice writes it once: the
// welcome, and the news that a setup was undone.
func TestStepsWriteOnce(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ada, _ := acme(t, db) // its welcome is written once already
	steps := NewSteps(db, nil)
	o := tenancy.Org{ID: org, Name: "Acme Inc", Owner: ada, Email: "ada@acme.test"}
	for range 2 {
		if err := steps.Welcome(t.Context(), o); err != nil {
			t.Fatal(err)
		}
		if err := steps.SetupFailed(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []Kind{Welcome, SetupFailed} {
		want := []string{"ada email", "ada inbox"}
		if got := deliveries(t, db, org, kind); !slices.Equal(got, want) {
			t.Fatalf("%s: got %v, want %v, once", kind.Name, got, want)
		}
	}
}
