package billing

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/billing/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Account is how the tenant pays: its customer and its way to pay, at the provider.
type Account struct {
	Customer, Method string
}

// Account returns how the tenant pays. Without a way to pay it's
// ErrNoWayToPay, with the customer, when the provider has opened one.
func (s *Store) Account(ctx context.Context) (Account, error) {
	var a Account
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		row, err := s.q.WithTx(tx).GetCustomer(ctx, org)
		if err == nil && row.MethodID != nil {
			a.Method = *row.MethodID
		}
		a.Customer = row.CustomerID
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && a.Method == "" {
		return a, ErrNoWayToPay
	}
	return a, err
}

// Opened keeps the customer the provider opened for the tenant, before it has
// a way to pay. A customer that's kept already stays.
func (s *Store) Opened(ctx context.Context, customer string) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		return s.q.WithTx(tx).OpenCustomer(ctx, db.OpenCustomerParams{TenantID: org, CustomerID: customer})
	})
}

// SaveAccount keeps how the tenant pays from now on. When its subscription is
// past due, the workflow hears of it, and tries the new way to pay at once.
func (s *Store) SaveAccount(ctx context.Context, a Account) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		err := q.SaveCustomer(ctx, db.SaveCustomerParams{
			TenantID: org, CustomerID: a.Customer, MethodID: &a.Method,
		})
		if err != nil {
			return err
		}
		// The provider's ID for the card, never anything printed on it.
		method := audit.Target{Kind: "payment_method", ID: a.Method}
		err = audit.Record(ctx, tx, events.BillingAudit, "payment_method.attached", method)
		if err != nil {
			return err
		}
		sub, err := q.GetSubscription(ctx, org)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && sub.Status != string(PastDue) {
			return nil // nothing is waiting for a way to pay
		}
		if err != nil {
			return err
		}
		attached := &billingv1.PaymentMethodAttached{SubscriptionId: sub.ID.String()}
		return events.Add(ctx, tx, events.MethodAttached, attached)
	})
}
