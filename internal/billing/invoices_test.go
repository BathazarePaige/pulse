package billing

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.temporal.io/sdk/testsuite"

	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// fakeProvider is a payment provider inside the test. Every charge is answered
// at once, as pending, and then the outcome is recorded as the webhook would
// record it: paid, declined, or, for a provider that never answers, nothing.
type fakeProvider struct {
	store   *Store
	outcome pay.Status
	later   []pay.Status // the charges after the first, in turn, and the last one again
	charges atomic.Int32
}

func (f *fakeProvider) Customer(context.Context, uuid.UUID, string) (string, error) {
	return "cus_test", nil
}

func (f *fakeProvider) Attach(context.Context, string, string) (string, error) {
	return "pm_test", nil
}

func (f *fakeProvider) Charge(ctx context.Context, c pay.Charge) (pay.Payment, error) {
	outcome := f.outcome
	if n := int(f.charges.Add(1)); n > 1 && len(f.later) > 0 {
		outcome = f.later[min(n-2, len(f.later)-1)]
	}
	p := pay.Payment{ID: "ch_" + c.Key, Status: outcome, Reason: "card_declined"}
	if outcome != pay.Pending {
		e := pay.Event{ID: "evt_" + uuid.NewV7().String(), Payment: p, Amount: c.Amount,
			Tenant: c.Tenant, Invoice: c.Invoice}
		if _, err := f.store.Received(ctx, e); err != nil {
			return pay.Payment{}, err
		}
	}
	return pay.Payment{ID: p.ID, Status: pay.Pending}, nil
}

// paying is a new organization that has started paying for Pro.
func paying(t *testing.T, s *Store) context.Context {
	t.Helper()
	org, e := signUp(t, s)
	if _, err := trials(s).Handle(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(org, TrialConverted, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	return org
}

// billed is the total of every invoice an organization has, oldest first.
func billed(t *testing.T, s *Store, ctx context.Context) []int64 {
	t.Helper()
	invoices, err := s.Invoices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var totals []int64
	for _, inv := range slices.Backward(invoices) {
		totals = append(totals, inv.Total.Amount)
	}
	return totals
}

// Acme pays, then moves up to Business. Everything it owes moves onto one
// invoice, whose total is the sum of its lines, and a second try changes
// nothing. Not even the service may change a line afterwards.
func TestInvoiceTakesWhatIsOwedOnce(t *testing.T) {
	s := newStore(t)
	acme := paying(t, s)
	business, err := s.Price(acme, "business-monthly-2026")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ChangePrice(acme, business, time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	owes := owed(t, s, acme) // Pro, a credit for it, and Business
	var sum int64
	for _, amount := range owes {
		sum += amount
	}

	first, err := s.Invoice(acme)
	if err != nil || first.Status != Open || first.Number == 0 || len(first.Lines) != len(owes) ||
		first.Total.Amount != sum {
		t.Fatalf("got %+v, %v, want an open invoice of %d, with %d lines", first, err, sum, len(owes))
	}
	if got := owed(t, s, acme); len(got) > 0 {
		t.Fatalf("still owes %v after the invoice", got)
	}
	again, err := s.Invoice(acme)
	if err != nil || again.ID != first.ID || again.Number != first.Number || len(again.Lines) != len(owes) {
		t.Fatalf("the second try got %+v, %v, want the same invoice", again, err)
	}

	err = tenant.InTx(acme, s.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(acme, "UPDATE invoice_lines SET amount = 1 WHERE invoice_id = $1", first.ID)
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("changing a line: got %v, want permission denied", err)
	}
}

// Twenty organizations are invoiced at the same moment, while another finalize
// holds a number and then fails. The twenty numbers still follow each other,
// starting with the one that was given back.
func TestNumbersHaveNoGaps(t *testing.T) {
	s := newStore(t)
	orgs := make([]context.Context, 20)
	for i := range orgs {
		orgs[i] = paying(t, s)
	}
	failed, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var lost int64
	if err := failed.QueryRow(t.Context(), "SELECT next_invoice_number()").Scan(&lost); err != nil {
		t.Fatal(err)
	}

	numbers := make([]int64, len(orgs))
	var wg sync.WaitGroup
	for i, org := range orgs {
		wg.Go(func() {
			inv, err := s.Invoice(org)
			if err != nil {
				t.Error(err)
			}
			numbers[i] = inv.Number
		})
	}
	time.Sleep(100 * time.Millisecond) // they all wait for the counter now
	if err := failed.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	wg.Wait()
	took := time.Since(began)

	slices.Sort(numbers)
	for i, n := range numbers {
		if n != lost+int64(i) {
			t.Fatalf("numbers %v, want %d to %d", numbers, lost, lost+int64(len(numbers))-1)
		}
	}
	t.Logf("numbers %d to %d, no gaps, in %v, one finalize at a time", numbers[0],
		numbers[len(numbers)-1], took.Round(time.Millisecond))
}

// The provider sends the same event twice, and then a late failure for the
// same invoice. The invoice is paid once, announced once, and stays paid.
func TestEventsActOnce(t *testing.T) {
	s := newStore(t)
	acme := paying(t, s)
	inv, err := s.Invoice(acme)
	if err != nil {
		t.Fatal(err)
	}
	org, _ := tenant.From(acme)
	paid := pay.Event{
		ID: "evt_" + uuid.NewV7().String(), Payment: pay.Payment{ID: "ch_test", Status: pay.Succeeded},
		Amount: inv.Total, Tenant: org, Invoice: inv.ID,
	}
	for _, want := range []bool{true, false} {
		if fresh, err := s.Received(t.Context(), paid); err != nil || fresh != want {
			t.Fatalf("got fresh %v, %v, want %v", fresh, err, want)
		}
	}
	late := paid
	late.ID, late.Payment.Status = "evt_"+uuid.NewV7().String(), pay.Failed
	if _, err := s.Received(t.Context(), late); err != nil {
		t.Fatal(err)
	}
	if got, err := s.InvoiceByID(acme, inv.ID); err != nil || got.Status != Paid {
		t.Fatalf("got %+v, %v, want it paid", got, err)
	}
	if n := announced(t, s, acme, events.InvoicePaid); n != 1 {
		t.Fatalf("paid was announced %d times, want once", n)
	}
	if n := announced(t, s, acme, events.InvoicePaymentFailed); n != 0 {
		t.Fatalf("a failure was announced %d times, want none", n)
	}
}

// A trial ends with a way to pay on file. It's invoiced and charged once, and
// the workflow waits to hear how that went: paid, declined, or not a word.
func TestPayingForATrial(t *testing.T) {
	tests := []struct {
		name        string
		outcome     pay.Status
		news        bool   // the webhook's event reaches the workflow
		soon, later Status // a few minutes after the charge, and after the hour
		invoice     InvoiceStatus
	}{
		{"paid", pay.Succeeded, true, Active, Active, Paid},
		{"declined", pay.Failed, true, PastDue, PastDue, Open},
		{"no answer", pay.Pending, false, Active, PastDue, Open},
	}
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
			provider := &fakeProvider{store: s, outcome: tt.outcome}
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
				if invoices, _ := s.Invoices(acme); tt.news && len(invoices) == 1 {
					news := Outcome{Invoice: invoices[0].ID, Paid: tt.outcome == pay.Succeeded}
					env.SignalWorkflow(SignalPayment, news)
				}
			}, ends+time.Minute)
			var soon, later Status
			env.RegisterDelayedCallback(func() { soon = status() }, ends+10*time.Minute)
			env.RegisterDelayedCallback(func() { later = status(); env.CancelWorkflow() }, ends+2*time.Hour)
			env.ExecuteWorkflow(Lifecycle, snapshot(org, sub))

			invoices, err := s.Invoices(acme)
			if err != nil || len(invoices) != 1 || invoices[0].Status != tt.invoice ||
				invoices[0].Total.Amount != 2900 || provider.charges.Load() != 1 {
				t.Fatalf("got %+v, %v, %d charges, want one %s invoice of Pro, charged once",
					invoices, err, provider.charges.Load(), tt.invoice)
			}
			if soon != tt.soon || later != tt.later {
				t.Fatalf("%s, then %s, want %s, then %s", soon, later, tt.soon, tt.later)
			}
		})
	}
}
