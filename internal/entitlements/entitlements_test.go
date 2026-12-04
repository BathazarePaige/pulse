package entitlements

import (
	"errors"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/entitlements/migrations"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/tenant/tenanttest"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	return NewStore(pgtest.Open(t, "entitlements", migrations.FS))
}

// billed is billing's word on org's subscription: a plan, a status, and when.
func billed(t *testing.T, org uuid.UUID, plan, status string, at time.Time) events.Event {
	t.Helper()
	payload, err := proto.Marshal(&billingv1.SubscriptionChanged{PlanId: plan, Status: status})
	if err != nil {
		t.Fatal(err)
	}
	return events.Event{
		ID: uuid.NewV7(), Type: events.SubscriptionChanged, Tenant: org, Time: at, Payload: payload,
	}
}

// announced counts what the outbox told the other services about org.
func announced(t *testing.T, s *Store, org uuid.UUID) int {
	t.Helper()
	var n int
	ctx := tenant.With(t.Context(), org)
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		const count = "SELECT count(*) FROM outbox WHERE tenant_id = $1 AND type = $2"
		return tx.QueryRow(ctx, count, org, events.EntitlementsChanged).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Every plan in the catalog grants every key, so no key is ever missing.
func TestEveryPlanGrantsEveryKey(t *testing.T) {
	s := newStore(t)
	const missing = `SELECT g.plan_id FROM grants g GROUP BY g.plan_id
		HAVING count(*) <> (SELECT count(*) FROM features)`
	var plan string
	err := s.db.QueryRow(t.Context(), missing).Scan(&plan)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("plan %q doesn't grant every key: %v", plan, err)
	}
}

// What Acme may do follows billing's word, each word counted once and an old
// one ignored, with an override on top until it expires. Canceled is none.
func TestResolve(t *testing.T) {
	s := newStore(t)
	org := uuid.NewV7()
	acme := tenant.With(t.Context(), org)
	consumer := events.NewConsumer(nil, s.db, "entitlements-subscriptions", events.Subscriptions,
		s.Subscribed, slog.New(slog.DiscardHandler))
	now := time.Now()
	hear := func(e events.Event) func() {
		return func() {
			for range 2 {
				if _, err := consumer.Handle(t.Context(), e); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	override := func(value int64, expires time.Time) func() {
		return func() {
			o := Override{Key: "monitors", Value: value, Reason: "a deal", GrantedBy: "sales"}
			o.Expires = expires
			if _, err := s.SetOverride(asStaff(acme), o); err != nil {
				t.Fatal(err)
			}
		}
	}
	trial := billed(t, org, "pro", "trialing", now)
	starter := billed(t, org, "starter", "trialing", now.Add(time.Second))
	late := billed(t, org, "business", "active", now)
	canceled := billed(t, org, "starter", "canceled", now.Add(time.Minute))
	steps := []struct {
		name     string
		do       func()
		plan     string
		monitors int64
		told     int
	}{
		{"before billing says anything", func() {}, "none", 0, 0},
		{"a trial of Pro", hear(trial), "pro", 50, 1},
		{"down to Starter", hear(starter), "starter", 5, 2},
		{"an old word, late", hear(late), "starter", 5, 2},
		{"fifty more, for a month", override(55, now.Add(30*24*time.Hour)), "starter", 55, 3},
		{"an override that's over", override(55, now.Add(-time.Second)), "starter", 5, 4},
		{"canceled", hear(canceled), "none", 0, 5},
	}
	for _, step := range steps {
		step.do()
		set, err := s.Resolve(acme)
		if err != nil || set.Plan != step.plan || set.Limits["monitors"] != step.monitors {
			t.Fatalf("%s: got %s with %d monitors, %v, want %s with %d", step.name, set.Plan,
				set.Limits["monitors"], err, step.plan, step.monitors)
		}
		if told := announced(t, s, org); told != step.told {
			t.Fatalf("%s: told the other services %d times, want %d", step.name, told, step.told)
		}
	}
}

// An override names a key that exists, and that we let staff override.
func TestOverrideNeedsAKnownKey(t *testing.T) {
	s := newStore(t)
	acme := tenant.With(t.Context(), uuid.NewV7())
	for _, key := range []string{"monitor", "checks_in_flight"} {
		o := Override{Key: key, Value: 1, Reason: "a deal", GrantedBy: "sales"}
		o.Expires = time.Now().Add(time.Hour)
		if _, err := s.SetOverride(asStaff(acme), o); !errors.Is(err, ErrNotOverridable) {
			t.Fatalf("%s: got %v, want ErrNotOverridable", key, err)
		}
	}
}

// Who is on what, and the deals staff made, are each tenant's own business.
func TestNoLeaks(t *testing.T) {
	s := newStore(t)
	tables := map[string]string{
		"subscriptions": `INSERT INTO subscriptions (tenant_id, plan_id, status, changed_at)
			VALUES ($1, 'pro', 'active', now()) RETURNING id`,
		"overrides": `INSERT INTO overrides (tenant_id, key, value, reason, granted_by, expires_at)
			VALUES ($1, 'monitors', 55, 'a deal', 'sales', now() + interval '1 day') RETURNING id`,
	}
	for table, insert := range tables {
		t.Run(table, func(t *testing.T) {
			tenanttest.NoLeak(t, s.db, table, insert, uuid.NewV7(), uuid.NewV7())
		})
	}
}

// The plan a new organization's trial grants resolves from the first second,
// whether the step runs once or twice, and taking it back leaves nothing.
func TestGrantAndRevoke(t *testing.T) {
	s := newStore(t)
	steps, org := NewSteps(s, nil), tenancy.Org{ID: uuid.NewV7()}
	ctx := tenant.With(t.Context(), org.ID)
	for range 2 {
		trial := tenancy.Subscription{Plan: "pro", Status: "trialing"}
		if err := steps.Grant(t.Context(), org, trial); err != nil {
			t.Fatal(err)
		}
		if set, err := s.Resolve(ctx); err != nil || set.Plan != "pro" || set.Limits["monitors"] != 50 {
			t.Fatalf("granted: got %+v, %v", set, err)
		}
	}
	for range 2 {
		if err := steps.Revoke(t.Context(), org); err != nil {
			t.Fatal(err)
		}
	}
	if set, err := s.Resolve(ctx); err != nil || set.Plan != "none" || set.Limits["monitors"] != 0 {
		t.Fatalf("revoked: got %+v, %v", set, err)
	}
}
