package billing

import (
	"errors"
	"slices"
	"testing"
	"time"

	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

const days = 24 * time.Hour

// A year of Acme's subscription, on the real store, with time skipped: the
// trial, paying from day three, a downgrade, a cancel and its undo, and an
// invoice every month, paid, until the run hands over to a new one.
func TestAYearInMilliseconds(t *testing.T) {
	s := newStore(t)
	acme, e := signUp(t, s)
	if _, err := trials(s).Handle(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	org, _ := tenant.From(acme)
	sub, err := s.Subscription(acme)
	if err != nil {
		t.Fatal(err)
	}
	starter, err := s.Price(acme, "starter-monthly-2026")
	if err != nil {
		t.Fatal(err)
	}

	if err := s.SaveAccount(acme, Account{Customer: "cus_test", Method: "pm_test"}); err != nil {
		t.Fatal(err)
	}

	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivity(&Activities{store: s, provider: &fakeProvider{store: s, outcome: pay.Succeeded}})
	// What the API does: a change in the store, then the news, as a signal.
	change := func(after time.Duration, do func(at time.Time) (Subscription, error)) {
		env.RegisterDelayedCallback(func() {
			sub, err := do(env.Now())
			if err != nil {
				t.Error(err)
			}
			env.SignalWorkflow(SignalChanged, snapshot(org, sub))
		}, after)
	}
	change(3*days, func(at time.Time) (Subscription, error) { return s.PayNow(acme, at) })
	change(10*days, func(at time.Time) (Subscription, error) {
		sub, _, err := s.ChangePrice(acme, starter, at)
		return sub, err
	})
	change(100*days, func(at time.Time) (Subscription, error) { return s.Apply(acme, CancelRequested, at) })
	change(101*days, func(at time.Time) (Subscription, error) { return s.Apply(acme, CancelUndone, at) })

	began, start := time.Now(), env.Now()
	env.ExecuteWorkflow(Lifecycle, snapshot(org, sub))
	took := time.Since(began)

	var next *workflow.ContinueAsNewError
	if err := env.GetWorkflowError(); !errors.As(err, &next) {
		t.Fatalf("the workflow ended with %v, want it to continue as new", err)
	}
	// Pro from day three, then Starter for eleven renewals: twelve invoices, all paid.
	want := append([]int64{2900}, slices.Repeat([]int64{900}, 11)...)
	if got := billed(t, s, acme); !slices.Equal(got, want) {
		t.Fatalf("billed %v, want %v", got, want)
	}
	lasted := env.Now().Sub(start)
	t.Logf("%.0f days of a subscription in %v", lasted.Hours()/24, took.Round(time.Millisecond))
}

// A trial that ends with no way to pay is canceled, and that's the end of it.
func TestTrialEndsWithoutPayment(t *testing.T) {
	s := newStore(t)
	acme, e := signUp(t, s)
	if _, err := trials(s).Handle(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	org, _ := tenant.From(acme)
	sub, err := s.Subscription(acme)
	if err != nil {
		t.Fatal(err)
	}
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivity(&Activities{store: s})
	env.ExecuteWorkflow(Lifecycle, snapshot(org, sub))
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("the workflow is still going, or failed: %v", env.GetWorkflowError())
	}
	if sub, err := s.Subscription(acme); err != nil || sub.Status != Canceled || len(owed(t, s, acme)) > 0 {
		t.Fatalf("got %+v, %v, want it canceled, owing nothing", sub, err)
	}
}
