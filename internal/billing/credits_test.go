package billing

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/money"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// asStaff is ctx with a member of Pulse's billing staff calling.
func asStaff(ctx context.Context) context.Context {
	bea := authn.Claims{Subject: authn.StaffSubject + "bea", Name: "Bea Okafor", Staff: true}
	return authn.With(ctx, bea)
}

// A month of credit pays a month's invoice, on a line of its own, and the
// invoice is paid at zero. What's left of a bigger credit waits for the next.
func TestCreditIsAppliedAndCarriedForward(t *testing.T) {
	s := newStore(t)
	acme := asStaff(paying(t, s)) // Pro, 29 dollars a month, owed already
	if _, err := s.Grant(acme, money.New(5000, "USD"), "ticket 4131: a promise", "Bea Okafor"); err != nil {
		t.Fatal(err)
	}
	inv, err := s.Invoice(acme)
	if err != nil {
		t.Fatal(err)
	}
	last := inv.Lines[len(inv.Lines)-1]
	if inv.Total.Amount != 0 || inv.Status != Paid || last.Amount.Amount != -2900 {
		t.Fatalf("got %+v, want a total of zero, paid, with a credit line of -29.00", inv)
	}
	left, err := s.Credits(acme)
	if err != nil || len(left) != 1 || left[0].Left.Amount != 2100 {
		t.Fatalf("got %+v, %v, want 21.00 of the credit left", left, err)
	}
}

// An invoice that comes out below zero isn't paid and forgotten: what we owe
// becomes a credit, and the invoice comes to zero.
func TestNegativeInvoiceBecomesACredit(t *testing.T) {
	s := newStore(t)
	acme := paying(t, s) // Pro, 29 dollars, owed already
	org, _ := tenant.From(acme)
	err := tenant.InTx(acme, s.db, func(tx pgx.Tx) error {
		const refund = `INSERT INTO pending_charges
			(tenant_id, subscription_id, description, amount, currency)
			SELECT $1, id, 'Back for an outage', -5000, 'USD' FROM subscriptions`
		_, err := tx.Exec(acme, refund, org)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := s.Invoice(acme)
	if err != nil || inv.Total.Amount != 0 || inv.Status != Paid {
		t.Fatalf("got %+v, %v, want an invoice of zero, paid", inv, err)
	}
	left, err := s.Credits(acme)
	if err != nil || len(left) != 1 || left[0].Left.Amount != 2100 {
		t.Fatalf("got %+v, %v, want a credit of 21.00", left, err)
	}
}
