package notify

import (
	"context"

	"github.com/jackc/pgx/v5"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Money is the handler for billing's dunning and account events, and for
// metering's quota alerts: one notification for each, for whoever looks
// after the money.
func Money(ctx context.Context, tx pgx.Tx, e events.Event) error {
	org, err := orgName(ctx, tx)
	if err != nil {
		return err
	}
	switch e.Type {
	case events.AttemptFailed:
		var f billingv1.AttemptFailed
		if err := e.Decode(&f); err != nil {
			return err
		}
		p := Payment{Org: org, Invoice: f.GetInvoiceNumber(), Attempt: f.GetAttempt()}
		if f.GetNextAttemptAt() != nil {
			p.NextAttempt = f.GetNextAttemptAt().AsTime()
		}
		if f.GetSuspendAt() != nil {
			p.SuspendAt = f.GetSuspendAt().AsTime()
		}
		return Notify(ctx, tx, PaymentFailed, p, e.Time)
	case events.AccountSuspended:
		return Notify(ctx, tx, AccountSuspended, Org{Org: org}, e.Time)
	case events.AccountRestored:
		return Notify(ctx, tx, AccountRestored, Org{Org: org}, e.Time)
	case events.QuotaReached:
		var q meteringv1.QuotaReached
		if err := e.Decode(&q); err != nil {
			return err
		}
		return Notify(ctx, tx, QuotaReached, Quota{
			Org: org, Percent: q.GetPercent(), Used: q.GetUsed(), Included: q.GetIncluded(),
			Hard: q.GetHard(), Resets: q.GetPeriodEnd().AsTime(),
		}, e.Time)
	}
	return nil // nothing to say about it
}
