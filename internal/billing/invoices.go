package billing

import (
	"cmp"
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/billing/db"
	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/money"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// An InvoiceStatus is where an invoice is in its life.
type InvoiceStatus string

const (
	Draft         InvoiceStatus = "draft"         // still being put together, with no number
	Open          InvoiceStatus = "open"          // finalized, numbered, and waiting to be paid
	Paid          InvoiceStatus = "paid"          // the money arrived
	Void          InvoiceStatus = "void"          // a mistake, canceled by a credit note
	Uncollectible InvoiceStatus = "uncollectible" // we gave up on it
)

// An Invoice is what an organization owes for one period, as a document. Once
// it's open, nothing on it changes.
type Invoice struct {
	ID         uuid.UUID
	Number     int64 // ours, in order, with no gaps
	Status     InvoiceStatus
	Start, End time.Time
	Total      money.Money
	Lines      []Line
	PaidAt     *time.Time
}

// A Line is one thing on an invoice: a period's price, a credit, a charge.
type Line struct {
	Description string
	Amount      money.Money
}

// Invoice bills the tenant's current period. Everything the subscription owes
// moves onto a new invoice, which is finalized with the next number, in one
// transaction. A period that has its invoice already gets that one back.
func (s *Store) Invoice(ctx context.Context) (Invoice, error) {
	var inv Invoice
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		// The subscription stays locked, so nothing new is owed while we bill.
		row, err := q.LockSubscription(ctx, org)
		if err != nil {
			return err
		}
		sub, err := load(ctx, q, row)
		if err != nil {
			return err
		}
		period := db.InvoiceForPeriodParams{TenantID: org, SubscriptionID: sub.ID, PeriodStart: sub.Start}
		done, err := q.InvoiceForPeriod(ctx, period)
		if err == nil {
			inv, err = loadInvoice(ctx, q, done)
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		draft, err := q.DraftInvoice(ctx, db.DraftInvoiceParams{
			TenantID: org, SubscriptionID: sub.ID, PeriodStart: sub.Start, PeriodEnd: sub.End,
			Currency: string(sub.Price.Amount.Currency),
		})
		if err != nil {
			return err
		}
		lines, err := q.MoveCharges(ctx, db.MoveChargesParams{
			TenantID: org, SubscriptionID: sub.ID, InvoiceID: draft.ID,
		})
		if err != nil || len(lines) == 0 {
			return cmp.Or(err, errUnchanged) // nothing owed: no invoice, and no number
		}
		total := money.New(0, sub.Price.Amount.Currency)
		for _, line := range lines {
			if total, err = total.Add(money.New(line.Amount, money.Currency(line.Currency))); err != nil {
				return err
			}
		}
		// What we owe the customer comes off what they owe us.
		if total, err = applyCredits(ctx, tx, draft.ID, total); err != nil {
			return err
		}
		open, err := q.FinalizeInvoice(ctx, db.FinalizeInvoiceParams{
			TenantID: org, ID: draft.ID, Total: total.Amount,
		})
		if err == nil && total.Amount == 0 {
			now := time.Now().UTC()
			open, err = q.MarkPaid(ctx, db.MarkPaidParams{TenantID: org, ID: open.ID, At: &now})
		}
		if err != nil {
			return err
		}
		inv, err = loadInvoice(ctx, q, open)
		return err
	})
	if errors.Is(err, errUnchanged) {
		return Invoice{}, nil
	}
	return inv, err
}

// Invoices returns the tenant's invoices, newest first, without their lines.
func (s *Store) Invoices(ctx context.Context) ([]Invoice, error) {
	var out []Invoice
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		rows, err := s.q.WithTx(tx).ListInvoices(ctx, org)
		for _, row := range rows {
			out = append(out, invoiceFromRow(row))
		}
		return err
	})
	return out, err
}

// InvoiceByID returns one of the tenant's invoices, with its lines.
func (s *Store) InvoiceByID(ctx context.Context, id uuid.UUID) (Invoice, error) {
	var inv Invoice
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		row, err := q.GetInvoice(ctx, db.GetInvoiceParams{TenantID: org, ID: id})
		if err != nil {
			return err
		}
		inv, err = loadInvoice(ctx, q, row)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Invoice{}, ErrNoInvoice
	}
	return inv, err
}

// Received acts on an event from the payment provider, once: its ID is kept
// in the same transaction as what it does, so a second delivery changes
// nothing. It runs as the tenant on the event, which we put on the charge
// ourselves, and which the provider's signature vouches for.
func (s *Store) Received(ctx context.Context, e pay.Event) (fresh bool, err error) {
	ctx = tenant.With(ctx, e.Tenant)
	err = tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		n, err := q.RecordProviderEvent(ctx, e.ID)
		if fresh = n == 1; err != nil || !fresh {
			return err
		}
		row, err := q.LockInvoice(ctx, db.LockInvoiceParams{TenantID: e.Tenant, ID: e.Invoice})
		if err != nil {
			return err
		}
		if row.Total != e.Amount.Amount || row.Currency != string(e.Amount.Currency) {
			return ErrWrongAmount
		}
		switch e.Payment.Status {
		case pay.Succeeded:
			now := time.Now().UTC()
			paid, err := q.MarkPaid(ctx, db.MarkPaidParams{
				TenantID: e.Tenant, ID: e.Invoice, At: &now, PaymentID: &e.Payment.ID,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // paid already: once is enough
			}
			if err != nil {
				return err
			}
			return events.Add(ctx, tx, events.InvoicePaid, news(paid, ""))
		case pay.Failed:
			if InvoiceStatus(row.Status) != Open {
				return nil // a late failure never takes a payment back
			}
			return events.Add(ctx, tx, events.InvoicePaymentFailed, news(row, e.Payment.Reason))
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNoInvoice
	}
	return fresh, err
}

// Failed counts a failed try at an open invoice, and says so with an event,
// once. next is when we try again, and suspend when the organization is
// suspended. Either can be zero: no more tries, or suspended already.
func (s *Store) Failed(
	ctx context.Context, inv Invoice, attempt int, next, suspend time.Time,
) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		_, err := s.q.WithTx(tx).CountAttempt(ctx, db.CountAttemptParams{
			TenantID: org, ID: inv.ID, Attempt: int32(attempt),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // told already, or it isn't open any more
		}
		if err != nil {
			return err
		}
		msg := &billingv1.AttemptFailed{
			InvoiceId: inv.ID.String(), InvoiceNumber: inv.Number, Attempt: int32(attempt),
		}
		if !next.IsZero() {
			msg.NextAttemptAt = timestamppb.New(next)
		}
		if !suspend.IsZero() {
			msg.SuspendAt = timestamppb.New(suspend)
		}
		return events.Add(ctx, tx, events.AttemptFailed, msg)
	})
}

// news is the event that says how an invoice's payment went.
func news(row db.Invoice, reason string) *billingv1.InvoicePayment {
	return &billingv1.InvoicePayment{
		InvoiceId: row.ID.String(), SubscriptionId: row.SubscriptionID.String(),
		Number: *row.Number, Reason: reason,
	}
}

func loadInvoice(ctx context.Context, q *db.Queries, row db.Invoice) (Invoice, error) {
	inv := invoiceFromRow(row)
	lines, err := q.InvoiceLines(ctx, db.InvoiceLinesParams{TenantID: row.TenantID, InvoiceID: row.ID})
	for _, l := range lines {
		inv.Lines = append(inv.Lines, Line{l.Description, money.New(l.Amount, money.Currency(l.Currency))})
	}
	return inv, err
}

func invoiceFromRow(row db.Invoice) Invoice {
	inv := Invoice{
		ID: row.ID, Status: InvoiceStatus(row.Status), Start: row.PeriodStart.UTC(), End: row.PeriodEnd.UTC(),
		Total: money.New(row.Total, money.Currency(row.Currency)), PaidAt: row.PaidAt,
	}
	if row.Number != nil {
		inv.Number = *row.Number
	}
	return inv
}
