package billing

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/temporal"

	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Every billing step, twice: whatever a step did once, twice does the same.
func TestStepsTwice(t *testing.T) {
	s := newStore(t)
	acme, _ := signUp(t, s)
	org, _ := tenant.From(acme)
	steps := NewSteps(s, &fakeProvider{store: s}, nil)
	o := tenancy.Org{ID: org, Name: "Acme Inc", Email: "ada@acme.test"}

	var trial tenancy.Subscription
	for range 2 {
		sub, err := steps.StartTrial(t.Context(), o)
		if err != nil || trial.ID != uuid.Nil() && sub.ID != trial.ID || sub.Status != "trialing" {
			t.Fatalf("got %+v, %v, want the same trial", sub, err)
		}
		trial = sub
		if err := steps.OpenAccount(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"trialing", "canceled"} {
		was, err := steps.EndSubscription(t.Context(), o)
		if err != nil || was.Status != want {
			t.Fatalf("ended %+v, %v, want it %s before", was, err, want)
		}
	}
	for range 2 {
		if err := steps.ResumeSubscription(t.Context(), o, trial); err != nil {
			t.Fatal(err)
		}
	}
	// The trial, canceled, and the one that picked it up, with the same end.
	if n := count(t, s, acme, "SELECT count(*) FROM subscriptions WHERE tenant_id = $1"); n != 2 {
		t.Fatalf("%d subscriptions, want two", n)
	}
	sub, err := s.Subscription(acme)
	if err != nil || sub.Status != Trialing || !sub.End.Equal(trial.End) {
		t.Fatalf("resumed %+v, %v, want the rest of the trial", sub, err)
	}
	if a, err := s.Account(acme); a.Customer != "cus_test" || !errors.Is(err, ErrNoWayToPay) {
		t.Fatalf("got %+v, %v, want a customer with no way to pay yet", a, err)
	}
}

// refusing is a provider whose fraud rules turn every new customer away.
type refusing struct{ *fakeProvider }

func (refusing) Customer(context.Context, uuid.UUID, string) (string, error) {
	return "", fmt.Errorf("%w: a throwaway address", pay.ErrRefused)
}

// A provider's no is final: Temporal is told not to try again.
func TestOpenAccountRefused(t *testing.T) {
	s := newStore(t)
	acme, _ := signUp(t, s)
	org, _ := tenant.From(acme)
	steps := NewSteps(s, refusing{&fakeProvider{}}, nil)
	err := steps.OpenAccount(t.Context(), tenancy.Org{ID: org, Email: "art@throwaway.test"})
	var final *temporal.ApplicationError
	if !errors.As(err, &final) || !final.NonRetryable() {
		t.Fatalf("got %v, want a refusal that isn't retried", err)
	}
}

// count runs a query that counts, as the tenant.
func count(t *testing.T, s *Store, ctx context.Context, query string) int {
	t.Helper()
	org, _ := tenant.From(ctx)
	var n int
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error { return tx.QueryRow(ctx, query, org).Scan(&n) })
	if err != nil {
		t.Fatal(err)
	}
	return n
}
