package analytics

import (
	"context"
	"errors"
	"math/rand/v2"
	"testing"
	"time"
	"uuid"

	"google.golang.org/protobuf/proto"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/platform/clickhouse"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// century is a store for a test of Pulse's own numbers. Those cover every
// customer, so the tests keep to the last century, which nothing real is
// in, and clear it before and after.
func century(t *testing.T) *Store {
	t.Helper()
	s := newStore(t)
	cfg, err := config.Load("analytics", "", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	owner, err := clickhouse.Open(t.Context(), cfg.ClickHouseOwner)
	if err != nil {
		t.Fatal(err)
	}
	clear := func() {
		const old = "DELETE FROM subscription_changes WHERE at < '2000-01-01'"
		if err := owner.Exec(context.Background(), old); err != nil {
			t.Fatal(err)
		}
	}
	clear()
	t.Cleanup(func() {
		clear()
		owner.Close()
	})
	return s
}

// A change is one thing billing announced about a customer's subscription.
type change struct {
	org, sub     uuid.UUID
	day          string // like 1999-03-04
	subject      string
	status, plan string
	every        string
}

// prices are the catalog's, a month: a year costs ten.
var prices = map[string]int64{"starter": 900, "pro": 2900, "business": 9900}

// event is a change as billing's outbox writes it.
func (c change) event(t *testing.T) events.Event {
	t.Helper()
	at, err := time.Parse(time.DateOnly, c.day)
	if err != nil {
		t.Fatal(err)
	}
	amount := prices[c.plan]
	if c.every == "year" {
		amount *= 10
	}
	payload, err := proto.Marshal(&billingv1.SubscriptionChanged{
		SubscriptionId: c.sub.String(), PlanId: c.plan, Status: c.status,
		Amount: amount, Currency: "USD", Interval: c.every,
	})
	if err != nil {
		t.Fatal(err)
	}
	return events.Event{ID: uuid.NewV7(), Type: c.subject, Tenant: c.org, Time: at.Add(10 * time.Hour),
		Payload: payload}
}

// store hands the events to the store the way the consumer does: one batch.
func store(t *testing.T, s *Store, batch ...events.Event) {
	t.Helper()
	if err := s.Changes(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
}

const (
	created  = events.SubscriptionCreated
	changed  = events.SubscriptionChanged
	canceled = events.SubscriptionCanceled
)

// The ledger worked out by hand, for March 1999: ten customers, and every
// awkward case. Hooli upgrades and leaves in the same month, Umbrella pays
// for a year, Cyberdyne comes back, Tyrell's trial never pays, and Wonka's
// trial hasn't ended. The events arrive in no order at all.
func TestTheBridgeMatchesTheLedger(t *testing.T) {
	s := century(t)
	id := func() uuid.UUID { return uuid.NewV7() }
	initech, hooli, umbrella, stark, wayne := id(), id(), id(), id(), id()
	cyberdyne, soylent, tyrell, wonka, oscorp := id(), id(), id(), id(), id()
	back, first := id(), id()
	ledger := []change{
		{initech, initech, "1999-01-10", created, "active", "starter", "month"},
		{hooli, hooli, "1999-01-10", created, "active", "pro", "month"},
		{umbrella, umbrella, "1999-01-10", created, "active", "pro", "year"},
		{stark, stark, "1999-01-10", created, "active", "business", "month"},
		{wayne, wayne, "1999-01-10", created, "active", "pro", "month"},
		{cyberdyne, first, "1999-01-05", created, "active", "starter", "month"},
		{cyberdyne, first, "1999-01-20", canceled, "canceled", "starter", "month"},
		{soylent, soylent, "1999-02-20", created, "trialing", "pro", "month"},
		{tyrell, tyrell, "1999-02-21", created, "trialing", "pro", "month"},
		// March.
		{initech, initech, "1999-03-03", changed, "active", "pro", "month"},
		{hooli, hooli, "1999-03-04", changed, "active", "business", "month"},
		{hooli, hooli, "1999-03-20", canceled, "canceled", "business", "month"},
		{stark, stark, "1999-03-10", changed, "active", "pro", "month"},
		{wayne, wayne, "1999-03-11", canceled, "canceled", "pro", "month"},
		{cyberdyne, back, "1999-03-12", created, "active", "pro", "month"},
		{soylent, soylent, "1999-03-06", changed, "active", "starter", "month"},
		{tyrell, tyrell, "1999-03-07", canceled, "canceled", "pro", "month"},
		{wonka, wonka, "1999-03-25", created, "trialing", "pro", "month"},
		{oscorp, oscorp, "1999-03-15", created, "active", "business", "year"},
	}
	var batch []events.Event
	for _, c := range ledger {
		batch = append(batch, c.event(t))
	}
	rand.Shuffle(len(batch), func(i, j int) { batch[i], batch[j] = batch[j], batch[i] })
	store(t, s, batch...)

	months, err := s.Months(t.Context(), time.Date(1999, 3, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	march := months[0]
	want := Month{
		Start: time.Date(1999, 3, 1, 0, 0, 0, 0, time.UTC), Opening: 19017,
		New: 9150, Expansion: 9000, Contraction: 7000, Churn: 12800, Reactivation: 2900,
		Closing: 20267, CustomersStart: 5, CustomersLost: 2, Customers: 6,
		TrialsEnded: 2, TrialsConverted: 1,
	}
	if !march.Start.Equal(want.Start) {
		t.Fatalf("the first month is %s", march.Start)
	}
	march.Start = want.Start
	if march != want {
		t.Fatalf("March is\n%+v\nand the ledger says\n%+v", march, want)
	}
	closing, err := s.Closing(t.Context(), time.Date(1999, 4, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || closing != want.Closing {
		t.Fatalf("every customer's last change adds up to %d (%v), the bridge says %d", closing, err,
			want.Closing)
	}
}

// Each of the five movements, and the changes that are none of them.
func TestMovements(t *testing.T) {
	tests := []struct {
		name    string
		changes [][4]string // subject, status, plan, every
		want    string
		delta   int64
	}{
		{"a trial that pays is new", [][4]string{
			{created, "trialing", "pro", "month"}, {changed, "active", "starter", "month"}}, "new", 900},
		{"a yearly plan is new, a twelfth", [][4]string{
			{created, "active", "pro", "year"}}, "new", 2417},
		{"an upgrade is expansion", [][4]string{
			{created, "active", "starter", "month"}, {changed, "active", "pro", "month"}},
			"expansion", 2000},
		{"a downgrade is contraction", [][4]string{
			{created, "active", "business", "month"}, {changed, "active", "pro", "month"}},
			"contraction", -7000},
		{"leaving is churn", [][4]string{
			{created, "active", "pro", "month"}, {canceled, "canceled", "pro", "month"}}, "churn", -2900},
		{"coming back is reactivation", [][4]string{
			{created, "active", "pro", "month"}, {canceled, "canceled", "pro", "month"},
			{created, "active", "pro", "month"}}, "reactivation", 2900},
		{"a trial that ends unpaid moves nothing", [][4]string{
			{created, "trialing", "pro", "month"}, {canceled, "canceled", "pro", "month"}}, "none", 0},
		{"past due still counts", [][4]string{
			{created, "active", "pro", "month"}, {changed, "past_due", "pro", "month"}}, "none", 0},
	}
	s := century(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org, sub := uuid.NewV7(), uuid.NewV7()
			var batch []events.Event
			for i, c := range tt.changes {
				if i > 0 && c[0] == created {
					sub = uuid.NewV7() // coming back is a new subscription
				}
				day := time.Date(1998, 1, 1+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
				batch = append(batch, change{org, sub, day, c[0], c[1], c[2], c[3]}.event(t))
			}
			store(t, s, batch...)
			movement, delta := last(t, s, org)
			if movement != tt.want || delta != tt.delta {
				t.Fatalf("the last change is %s of %d, want %s of %d", movement, delta, tt.want, tt.delta)
			}
		})
	}
}

// last is the movement and the delta of a customer's latest change.
func last(t *testing.T, s *Store, org uuid.UUID) (string, int64) {
	t.Helper()
	rows, err := s.everyone(t.Context(), `SELECT movement, delta FROM mrr_changes
		WHERE tenant_id = ? ORDER BY at DESC, event_id DESC LIMIT 1`, org)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var movement string
	var delta int64
	for rows.Next() {
		if err := rows.Scan(&movement, &delta); err != nil {
			t.Fatal(err)
		}
	}
	return movement, delta
}

// count is how many changes of org are stored.
func count(t *testing.T, s *Store, org uuid.UUID) uint64 {
	t.Helper()
	rows, err := s.everyone(t.Context(), "SELECT count() FROM subscription_changes WHERE tenant_id = ?", org)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var n uint64
	for rows.Next() {
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	return n
}

// An event delivered again, in the same batch or a later one, is stored
// once. And one that arrives before the change it follows still reads as
// what it was, because the order is billing's, not the stream's.
func TestEachChangeIsStoredOnceInOrder(t *testing.T) {
	s := century(t)
	org := uuid.NewV7()
	upgrade := change{org, org, "1997-02-01", changed, "active", "pro", "month"}.event(t)
	first := change{org, org, "1997-01-01", created, "active", "starter", "month"}.event(t)
	store(t, s, upgrade, upgrade)
	store(t, s, first, upgrade)
	if n := count(t, s, org); n != 2 {
		t.Fatalf("%d changes are stored, want 2", n)
	}
	if movement, delta := last(t, s, org); movement != "expansion" || delta != 2000 {
		t.Fatalf("the upgrade is %s of %d, want expansion of 2000", movement, delta)
	}
}

// A standing opens the history of a subscription we knew nothing about, and
// saying it twice changes nothing. One we know already keeps its history.
func TestStandingOpensTheHistoryOnce(t *testing.T) {
	s := century(t)
	newcomer, known := uuid.NewV7(), uuid.NewV7()
	store(t, s, change{known, known, "1996-01-01", created, "active", "pro", "month"}.event(t))
	for range 2 {
		store(t, s,
			change{newcomer, newcomer, "1996-02-01", events.Standing, "active", "business", "month"}.
				event(t),
			change{known, known, "1996-02-01", events.Standing, "active", "pro", "month"}.event(t))
	}
	if n := count(t, s, newcomer); n != 1 {
		t.Fatalf("the newcomer has %d changes, want its standing once", n)
	}
	if movement, delta := last(t, s, newcomer); movement != "standing" || delta != 9900 {
		t.Fatalf("the standing is %s of %d, want standing of 9900", movement, delta)
	}
	if n := count(t, s, known); n != 1 {
		t.Fatalf("the known customer has %d changes, want only its own", n)
	}
}

// Pulse's own numbers refuse anybody who works for a tenant.
func TestNumbersBelongToNoTenant(t *testing.T) {
	s := newStore(t)
	_, err := s.Months(tenant.With(t.Context(), uuid.NewV7()), time.Now())
	if !errors.Is(err, ErrPlatform) {
		t.Fatalf("a tenant's caller got %v, want ErrPlatform", err)
	}
}
