package billing

import (
	"context"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/billing/migrations"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// newStore returns a store on the Compose database.
func newStore(t *testing.T) *Store {
	t.Helper()
	return NewStore(pgtest.Open(t, "billing", migrations.FS), 14*24*time.Hour, 0)
}

// signUp is the event a new organization's sign-up sends, delivered to
// billing's consumer. It returns a context that works for that organization,
// whose rows are deleted when the test ends.
func signUp(t *testing.T, s *Store) (context.Context, events.Event) {
	t.Helper()
	org := uuid.NewV7()
	created := &identityv1.OrganizationCreated{OrganizationId: org.String(), Name: "Acme"}
	payload, err := proto.Marshal(created)
	if err != nil {
		t.Fatal(err)
	}
	e := events.Event{
		ID: uuid.NewV7(), Type: events.OrganizationCreated, Tenant: org,
		Time: time.Now().UTC().Add(-time.Minute), Payload: payload,
	}
	t.Cleanup(func() {
		ctx := tenant.With(context.Background(), org)
		_ = tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "DELETE FROM pending_charges WHERE tenant_id = $1", org)
			if err == nil {
				_, err = tx.Exec(ctx, "DELETE FROM subscriptions WHERE tenant_id = $1", org)
			}
			return err
		})
		// What a test announced never reaches a relay.
		_, _ = s.db.Exec(ctx, "UPDATE outbox SET published_at = now() WHERE tenant_id = $1", org)
	})
	return audit.AsPerson(tenant.With(t.Context(), org), uuid.NewV7(), "ada@acme.test"), e
}

// trials stands in for onboarding's first billing step: a sign-up, delivered
// as an event, starts the trial the way the step does.
func trials(s *Store) *events.Consumer {
	start := func(ctx context.Context, tx pgx.Tx, e events.Event) error {
		_, err := s.startTrial(ctx, tx, e.Tenant, e.Time)
		return err
	}
	return events.NewConsumer(nil, s.db, "billing-trials", events.OrganizationCreated, start,
		slog.New(slog.DiscardHandler))
}

// The same sign-up, delivered three times, is one trial: of Pro, for two
// weeks from the moment they signed up, for the tenant in the envelope.
func TestOneTrialPerSignUp(t *testing.T) {
	s := newStore(t)
	acme, e := signUp(t, s)
	consumer := trials(s)
	for _, want := range []bool{true, false, false} {
		fresh, err := consumer.Handle(t.Context(), e)
		if err != nil || fresh != want {
			t.Fatalf("got fresh %v, %v, want %v", fresh, err, want)
		}
	}
	// The same sign-up again, with a new event ID: still one subscription.
	e.ID = uuid.NewV7()
	if _, err := consumer.Handle(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	sub, err := s.Subscription(acme)
	if err != nil {
		t.Fatal(err)
	}
	if sub.Status != Trialing || sub.Price.PlanID != "pro" || !sub.End.Equal(e.Time.AddDate(0, 0, 14)) {
		t.Fatalf("got %+v, want a two week trial of Pro", sub)
	}
	var subs int
	const count = "SELECT count(*) FROM subscriptions WHERE tenant_id = $1"
	err = tenant.InTx(acme, s.db, func(tx pgx.Tx) error {
		return tx.QueryRow(acme, count, e.Tenant).Scan(&subs)
	})
	if err != nil || subs != 1 {
		t.Fatalf("%d subscriptions, %v, want one", subs, err)
	}
}
