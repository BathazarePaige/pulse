package billing

import (
	"slices"
	"testing"
	"time"
	"uuid"

	"go.temporal.io/sdk/testsuite"

	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// weeks is the schedule a product might pick: tries after three days, four
// more and a week more, suspended after three weeks, written off a month later.
var weeks = Schedule{
	Retries: []time.Duration{3 * days, 4 * days, 7 * days}, Grace: 21 * days, GiveUp: 30 * days,
}

// Acme's trial ends, and its card declines. Each case is what happens next,
// on the real store, with the schedule in weeks, and time skipped.
func TestDunning(t *testing.T) {
	const F, S = pay.Failed, pay.Succeeded
	tests := []struct {
		name     string
		first    pay.Status   // the charge when the trial ends
		later    []pay.Status // the charges after it, in turn
		on       time.Duration
		does     string // what Acme does then: adds a card, or a payment arrives late
		status   Status
		invoices []InvoiceStatus // newest first
		charges  int32

		failures, suspended, restored int // what Acme was told
	}{{
		name: "nobody pays", first: F, later: []pay.Status{F},
		status: Canceled, invoices: []InvoiceStatus{Uncollectible}, charges: 4, failures: 4, suspended: 1,
	}, {
		name: "the second try pays", first: F, later: []pay.Status{S},
		status: Active, invoices: []InvoiceStatus{Paid, Paid}, charges: 3, failures: 1, restored: 1,
	}, {
		name: "a new card on day one", first: F, later: []pay.Status{S}, on: 1 * days, does: "card",
		status: Active, invoices: []InvoiceStatus{Paid, Paid}, charges: 3, failures: 1, restored: 1,
	}, {
		name: "a payment two days late", first: pay.Pending, later: []pay.Status{S}, on: 2 * days,
		does: "late", status: Active, invoices: []InvoiceStatus{Paid, Paid}, charges: 2, failures: 1,
		restored: 1,
	}, {
		name: "a new card after the suspension", first: F, later: []pay.Status{F, F, F, S}, on: 40 * days,
		does: "card", status: Active, invoices: []InvoiceStatus{Paid, Paid}, charges: 6, failures: 4,
		suspended: 1, restored: 1,
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			acme, e := signUp(t, s)
			if _, err := trials(s).Handle(t.Context(), e); err != nil {
				t.Fatal(err)
			}
			if err := s.SaveAccount(acme, Account{Customer: "cus_test", Method: "pm_test"}); err != nil {
				t.Fatal(err)
			}
			org, _ := tenant.From(acme)
			sub, err := s.Subscription(acme)
			if err != nil {
				t.Fatal(err)
			}
			provider := &fakeProvider{store: s, outcome: tt.first, later: tt.later}
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			env.RegisterActivity(&Activities{store: s, provider: provider, schedule: weeks})

			status := func() Status {
				sub, err := s.Subscription(acme)
				if err != nil {
					t.Error(err)
				}
				return sub.Status
			}
			ends := sub.End.Sub(env.Now())
			env.RegisterDelayedCallback(func() {
				switch tt.does {
				case "card":
					env.SignalWorkflow(SignalMethod, nil)
				case "late":
					inv, _ := s.Invoices(acme)
					paid := pay.Event{
						ID: "evt_" + uuid.NewV7().String(), Payment: pay.Payment{ID: "ch_late", Status: S},
						Tenant: org, Invoice: inv[0].ID, Amount: inv[0].Total,
					}
					if _, err := s.Received(acme, paid); err != nil {
						t.Error(err)
					}
					env.SignalWorkflow(SignalPayment, Outcome{Invoice: inv[0].ID, Paid: true})
				}
			}, ends+tt.on)
			var soon Status
			env.RegisterDelayedCallback(func() { soon = status() }, ends+tt.on+2*time.Hour)
			env.RegisterDelayedCallback(env.CancelWorkflow, ends+60*days)
			began, start := time.Now(), env.Now()
			env.ExecuteWorkflow(Lifecycle, snapshot(org, sub))
			took := time.Since(began)

			invoices, err := s.Invoices(acme)
			var got []InvoiceStatus
			for _, inv := range invoices {
				got = append(got, inv.Status)
			}
			charges := provider.charges.Load()
			if err != nil || !slices.Equal(got, tt.invoices) || charges != tt.charges {
				t.Fatalf("invoices %v, %v, %d charges, want %v, %d", got, err, charges, tt.invoices,
					tt.charges)
			}
			if end := status(); end != tt.status || tt.does != "" && soon != tt.status {
				t.Fatalf("%s two hours after Acme acted, %s at the end, want %s", soon, end, tt.status)
			}
			told := []int{
				announced(t, s, acme, events.AttemptFailed),
				announced(t, s, acme, events.AccountSuspended),
				announced(t, s, acme, events.AccountRestored),
			}
			if want := []int{tt.failures, tt.suspended, tt.restored}; !slices.Equal(told, want) {
				t.Fatalf("told of %v failed tries, suspensions and restores, want %v", told, want)
			}
			lasted := env.Now().Sub(start) - ends
			t.Logf("%.0f days after the trial, in %v", lasted.Hours()/24, took.Round(time.Millisecond))
		})
	}
}
