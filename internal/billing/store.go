package billing

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/billing/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/money"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Every new organization gets a trial of Pro.
const trialPlan = "pro"

// Store keeps the catalog and the subscriptions in billing's own database.
type Store struct {
	db     *pgxpool.Pool
	q      *db.Queries
	trial  time.Duration
	period time.Duration
}

// NewStore returns a store that runs its queries on pool, and gives every new
// organization a trial that lasts trial. A period lasts its price's interval,
// or period, when that isn't zero: a demo can't wait a month.
func NewStore(pool *pgxpool.Pool, trial, period time.Duration) *Store {
	return &Store{db: pool, q: db.New(pool), trial: trial, period: period}
}

// periodEnd is when a period of price p that starts at t ends.
func (s *Store) periodEnd(p Price, t time.Time) time.Time {
	if s.period > 0 {
		return t.Add(s.period)
	}
	return p.Interval.After(t)
}

// Prices returns every price on offer, cheapest plan first. The catalog is
// the same for everybody, so no tenant is needed.
func (s *Store) Prices(ctx context.Context) ([]Price, error) {
	rows, err := s.q.ListPrices(ctx)
	prices := make([]Price, 0, len(rows))
	for _, row := range rows {
		prices = append(prices, priceFromRow(row))
	}
	return prices, err
}

// Price returns a price that's on offer, or ErrNoSuchPrice.
func (s *Store) Price(ctx context.Context, id string) (Price, error) {
	row, err := s.q.GetPrice(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !row.Active {
		return Price{}, ErrNoSuchPrice
	}
	return priceFromRow(row), err
}

// Subscription returns the subscription of the tenant in ctx.
func (s *Store) Subscription(ctx context.Context) (Subscription, error) {
	var sub Subscription
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		row, err := q.GetSubscription(ctx, org)
		if err != nil {
			return err
		}
		sub, err = load(ctx, q, row)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Subscription{}, ErrNotFound
	}
	return sub, err
}

// StartTrial gives the tenant its trial, from the moment start. It's a step
// of onboarding, so it can run twice: an organization that has a subscription
// already keeps it, and gets it back.
func (s *Store) StartTrial(ctx context.Context, start time.Time) (Subscription, error) {
	var sub Subscription
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) (err error) {
		org, _ := tenant.From(ctx)
		sub, err = s.startTrial(ctx, tx, org, start)
		return err
	})
	return sub, err
}

// startTrial is StartTrial, inside the tenant's transaction.
func (s *Store) startTrial(
	ctx context.Context, tx pgx.Tx, org uuid.UUID, start time.Time,
) (Subscription, error) {
	q := s.q.WithTx(tx)
	price, err := q.PriceOnOffer(ctx, db.PriceOnOfferParams{
		PlanID: trialPlan, Interval: string(Month), Currency: string(money.USD),
	})
	if err != nil {
		return Subscription{}, err
	}
	start = start.UTC()
	n, err := q.StartTrial(ctx, db.StartTrialParams{
		TenantID: org, PriceID: price.ID, CurrentPeriodStart: start, CurrentPeriodEnd: start.Add(s.trial),
	})
	if err != nil {
		return Subscription{}, err
	}
	row, err := q.GetSubscription(ctx, org)
	if err != nil {
		return Subscription{}, err
	}
	sub, err := load(ctx, q, row)
	if err != nil || n == 0 {
		return sub, err // it had one already: nothing new to announce
	}
	return sub, events.Add(ctx, tx, events.SubscriptionCreated, announce(row, sub.Price))
}

// End ends the tenant's subscription now, at the moment at, whatever it was
// doing, and returns it as it was. Nothing is refunded, and nothing more is
// charged. One that has ended already stays as it is.
func (s *Store) End(ctx context.Context, at time.Time) (was Subscription, err error) {
	_, err = s.change(ctx, func(_ *db.Queries, sub *Subscription) error {
		was = *sub
		if sub.Status == Canceled {
			return errUnchanged
		}
		sub.State, err = Next(sub.State, Closed)
		return err
	})
	return was, err
}

// Resume gives the tenant a subscription that picks up where was stopped, at
// the moment at: the same price, and whatever was left of its trial or its
// period. One that had nothing left starts as a trial that's over already, so
// its workflow converts it at once, the way it converts every trial: with a
// way to pay it's charged, and without one it ends again. An organization
// that has a live subscription already gets nothing new.
func (s *Store) Resume(ctx context.Context, was Subscription, at time.Time) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		status, end := Active, at
		if was.End.After(at) {
			end = was.End
		}
		if was.Status != Active && was.Status != PastDue {
			status = Trialing
		}
		var trialEnd *time.Time
		if status == Trialing {
			trialEnd = &end
		}
		n, err := q.ResumeSubscription(ctx, db.ResumeSubscriptionParams{
			TenantID: org, PriceID: was.Price.ID, Status: string(status),
			CurrentPeriodStart: at, CurrentPeriodEnd: end, TrialEnd: trialEnd,
		})
		if err != nil || n == 0 {
			return err
		}
		row, err := q.GetSubscription(ctx, org)
		if err != nil {
			return err
		}
		return events.Add(ctx, tx, events.SubscriptionCreated, announce(row, was.Price))
	})
}

// Apply moves the tenant's subscription with e, at the moment at. The new
// state, what it owes, and the event that says so commit together.
func (s *Store) Apply(ctx context.Context, e Event, at time.Time) (Subscription, error) {
	return s.change(ctx, func(q *db.Queries, sub *Subscription) error {
		return s.move(ctx, q, sub, e, at)
	})
}

// Ask is Apply for what a customer asks for, like canceling: it goes in their
// trail, as action.
func (s *Store) Ask(ctx context.Context, e Event, at time.Time, action string) (Subscription, error) {
	return s.change(ctx, func(q *db.Queries, sub *Subscription) error {
		return s.move(ctx, q, sub, e, at)
	}, func(tx pgx.Tx, was, is Subscription) error {
		return audit.Record(ctx, tx, events.BillingAudit, action, subscription(is),
			audit.Changed("cancel_at_period_end", was.CancelAtEnd, is.CancelAtEnd))
	})
}

// subscription is the subscription as the trail names it: by its plan.
func subscription(sub Subscription) audit.Target {
	return audit.Target{Kind: "subscription", ID: sub.ID.String(), Name: sub.Price.PlanName}
}

// move moves sub with e, at the moment at. A trial that converts starts its
// first paid period then, and owes its price.
func (s *Store) move(ctx context.Context, q *db.Queries, sub *Subscription, e Event, at time.Time) error {
	next, err := Next(sub.State, e)
	if err != nil {
		return err
	}
	sub.State = next
	if e != TrialConverted || next.Status != Active {
		return nil
	}
	sub.Start, sub.End, sub.TrialEnd = at, s.periodEnd(sub.Price, at), &at
	what := fmt.Sprintf("%s, %s to %s", sub.Price.PlanName, day(sub.Start), day(sub.End))
	return owe(ctx, q, *sub, what, sub.Price.Amount)
}

// ChangePrice moves the tenant's subscription to another price, at the
// moment at, and records what that costs.
func (s *Store) ChangePrice(ctx context.Context, to Price, at time.Time) (Subscription, Change, error) {
	var c Change
	sub, err := s.change(ctx, func(q *db.Queries, sub *Subscription) (err error) {
		if c, err = Quote(*sub, to, at); err != nil {
			return err
		}
		if c.At.After(at) {
			sub.NextPriceID = &to.ID // down: when the period ends
			return nil
		}
		from := sub.Price
		sub.Price, sub.End, sub.NextPriceID = to, c.End, nil
		if to.Interval != from.Interval {
			sub.Start = at
		}
		if c.Credit.Amount > 0 {
			credit := money.New(-c.Credit.Amount, c.Credit.Currency)
			if err := owe(ctx, q, *sub, "Unused time on "+from.PlanName, credit); err != nil {
				return err
			}
		}
		if c.Charge.Amount > 0 {
			return owe(ctx, q, *sub, "Remaining time on "+to.PlanName, c.Charge)
		}
		return nil
	}, func(tx pgx.Tx, was, is Subscription) error {
		next := is.Price.ID
		if is.NextPriceID != nil {
			next = *is.NextPriceID // a downgrade, at the end of the period
		}
		return audit.Record(ctx, tx, events.BillingAudit, "subscription.plan_changed", subscription(is),
			audit.Changed("price", was.Price.ID, next))
	})
	return sub, c, err
}

// change locks the tenant's subscription, lets fn change it, and saves it,
// with an event for the services that care. All in one transaction. A change
// a customer asked for is in their trail too: then is called last, with the
// subscription as it was, and as it is.
func (s *Store) change(
	ctx context.Context, fn func(q *db.Queries, sub *Subscription) error,
	then ...func(tx pgx.Tx, was, is Subscription) error,
) (Subscription, error) {
	var sub Subscription
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		row, err := q.LockSubscription(ctx, org)
		if err != nil {
			return err
		}
		if sub, err = load(ctx, q, row); err != nil {
			return err
		}
		before := sub
		was, suspended := sub.Status, sub.SuspendedAt != nil
		switch err := fn(q, &sub); {
		case errors.Is(err, errUnchanged):
			return nil // nothing to save, and nothing to announce
		case err != nil:
			return err
		}
		if sub.Status == Active {
			sub.SuspendedAt = nil // paid up: nothing is held back
		}
		row, err = q.SaveSubscription(ctx, db.SaveSubscriptionParams{
			TenantID: org, ID: sub.ID, PriceID: sub.Price.ID, Status: string(sub.Status),
			CurrentPeriodStart: sub.Start, CurrentPeriodEnd: sub.End, TrialEnd: sub.TrialEnd,
			CancelAtPeriodEnd: sub.CancelAtEnd, NextPriceID: sub.NextPriceID,
			SuspendedAt: sub.SuspendedAt,
		})
		if err != nil {
			return err
		}
		subject, msg := events.SubscriptionChanged, announce(row, sub.Price)
		if sub.Status == Canceled && was != Canceled {
			subject = events.SubscriptionCanceled
		}
		if err := events.Add(ctx, tx, subject, msg); err != nil {
			return err
		}
		for _, record := range then {
			if err := record(tx, before, sub); err != nil {
				return err
			}
		}
		// The organization's standing, for the services that hold back or give back.
		switch {
		case !suspended && sub.SuspendedAt != nil:
			return events.Add(ctx, tx, events.AccountSuspended, msg)
		case was == PastDue && sub.Status == Active:
			return events.Add(ctx, tx, events.AccountRestored, msg)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Subscription{}, ErrNotFound
	}
	return sub, err
}

// errUnchanged means a change looked at the subscription, and found nothing to do.
var errUnchanged = errors.New("nothing to change")

// EndTrial ends the tenant's trial, if it's still on and over at the moment
// at. With a way to pay on file, the first paid period starts where the trial
// ended. Without one, the subscription is canceled. A trial that has ended
// already stays as it is.
func (s *Store) EndTrial(ctx context.Context, at time.Time) (Subscription, error) {
	return s.change(ctx, func(q *db.Queries, sub *Subscription) error {
		if sub.Status != Trialing || at.Before(sub.End) {
			return errUnchanged
		}
		org, _ := tenant.From(ctx)
		c, err := q.GetCustomer(ctx, org)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && c.MethodID == nil {
			return s.move(ctx, q, sub, TrialExpired, at)
		}
		if err != nil {
			return err
		}
		return s.move(ctx, q, sub, TrialConverted, sub.End)
	})
}

// PayNow ends the tenant's trial at the moment at, instead of when it was due
// to, and its workflow converts it and charges it, as at any trial's end. It
// needs a way to pay.
func (s *Store) PayNow(ctx context.Context, at time.Time) (Subscription, error) {
	return s.change(ctx, func(q *db.Queries, sub *Subscription) error {
		if sub.Status != Trialing {
			return fmt.Errorf("%w: only a trial can start paying early", ErrNotAllowed)
		}
		org, _ := tenant.From(ctx)
		c, err := q.GetCustomer(ctx, org)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && c.MethodID == nil {
			return ErrNoWayToPay
		} else if err != nil {
			return err
		}
		// Nobody needs to hear that a trial ends soon, once they've ended it.
		_, err = q.MarkTrialReminded(ctx, db.MarkTrialRemindedParams{TenantID: org, At: &at})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		sub.End, sub.TrialEnd = at, &at
		return nil
	})
}

// Settle moves the subscription on with how one of its invoices went. It looks
// at the invoice itself: paid keeps it active, anything else makes it past due.
func (s *Store) Settle(ctx context.Context, invoice uuid.UUID) (Subscription, error) {
	return s.change(ctx, func(q *db.Queries, sub *Subscription) error {
		org, _ := tenant.From(ctx)
		inv, err := q.GetInvoice(ctx, db.GetInvoiceParams{TenantID: org, ID: invoice})
		if err != nil || sub.Status == Canceled {
			return cmp.Or(err, errUnchanged)
		}
		e := PaymentFailed
		if InvoiceStatus(inv.Status) == Paid {
			e = PaymentSucceeded
		}
		next, err := Next(sub.State, e)
		if err != nil || next == sub.State {
			return cmp.Or(err, errUnchanged)
		}
		sub.State = next
		return nil
	})
}

// Suspend suspends the organization while its subscription is past due, at the
// moment at. One that's suspended already, or paid, stays as it is.
func (s *Store) Suspend(ctx context.Context, at time.Time) (Subscription, error) {
	return s.change(ctx, func(_ *db.Queries, sub *Subscription) error {
		if sub.Status != PastDue || sub.SuspendedAt != nil {
			return errUnchanged
		}
		sub.SuspendedAt = &at
		return nil
	})
}

// GiveUp is the end of dunning. It looks at the invoice one last time: paid
// after all, the subscription is active again. Still open, the invoice is
// written off, and the subscription is canceled.
func (s *Store) GiveUp(ctx context.Context, invoice uuid.UUID) (Subscription, error) {
	return s.change(ctx, func(q *db.Queries, sub *Subscription) error {
		org, _ := tenant.From(ctx)
		inv, err := q.LockInvoice(ctx, db.LockInvoiceParams{TenantID: org, ID: invoice})
		if err != nil || sub.Status != PastDue {
			return cmp.Or(err, errUnchanged)
		}
		if InvoiceStatus(inv.Status) == Paid {
			sub.State, err = Next(sub.State, PaymentSucceeded)
			return err
		}
		if _, err := q.WriteOff(ctx, db.WriteOffParams{TenantID: org, ID: invoice}); err != nil {
			return err
		}
		sub.State, err = Next(sub.State, GaveUp)
		return err
	})
}

// Renew ends the tenant's period, if it's over at the moment at, and starts
// the next one, with its price owed. A downgrade that was waiting happens now,
// and a subscription that was canceling ends instead. A period that has been
// renewed already stays as it is.
func (s *Store) Renew(ctx context.Context, at time.Time) (Subscription, error) {
	return s.change(ctx, func(q *db.Queries, sub *Subscription) (err error) {
		if sub.Status == Trialing || sub.Status == Canceled || at.Before(sub.End) {
			return errUnchanged
		}
		if sub.State, err = Next(sub.State, PeriodEnded); err != nil || sub.Status == Canceled {
			return err
		}
		if sub.NextPriceID != nil {
			next, err := q.GetPrice(ctx, *sub.NextPriceID)
			if err != nil {
				return err
			}
			sub.Price, sub.NextPriceID = priceFromRow(next), nil
		}
		sub.Start, sub.End = sub.End, s.periodEnd(sub.Price, sub.End)
		what := fmt.Sprintf("%s, %s to %s", sub.Price.PlanName, day(sub.Start), day(sub.End))
		return owe(ctx, q, *sub, what, sub.Price.Amount)
	})
}

// RemindTrial says that the tenant's trial ends soon, once: a trial that was
// reminded already, or isn't a trial any more, gets nothing.
func (s *Store) RemindTrial(ctx context.Context, at time.Time) (Subscription, error) {
	var sub Subscription
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		q := s.q.WithTx(tx)
		row, err := q.MarkTrialReminded(ctx, db.MarkTrialRemindedParams{TenantID: org, At: &at})
		fresh := err == nil
		if errors.Is(err, pgx.ErrNoRows) {
			row, err = q.GetSubscription(ctx, org)
		}
		if err != nil {
			return err
		}
		if sub, err = load(ctx, q, row); err != nil || !fresh {
			return err
		}
		return events.Add(ctx, tx, events.TrialEnding, announce(row, sub.Price))
	})
	return sub, err
}

// owe records an amount the organization owes, or is owed when it's negative,
// for the next invoice to pick up.
func owe(ctx context.Context, q *db.Queries, sub Subscription, what string, m money.Money) error {
	org, _ := tenant.From(ctx)
	return q.AddCharge(ctx, db.AddChargeParams{
		TenantID: org, SubscriptionID: sub.ID, Description: what,
		Amount: m.Amount, Currency: string(m.Currency),
	})
}

func day(t time.Time) string {
	return t.Format(time.DateOnly)
}

// load turns a row into a Subscription, with its price.
func load(ctx context.Context, q *db.Queries, row db.Subscription) (Subscription, error) {
	price, err := q.GetPrice(ctx, row.PriceID)
	return Subscription{
		ID:          row.ID,
		State:       State{Status: Status(row.Status), CancelAtEnd: row.CancelAtPeriodEnd},
		Price:       priceFromRow(price),
		Start:       row.CurrentPeriodStart.UTC(),
		End:         row.CurrentPeriodEnd.UTC(),
		TrialEnd:    row.TrialEnd,
		NextPriceID: row.NextPriceID,
		SuspendedAt: row.SuspendedAt,
	}, err
}

func priceFromRow(row db.Catalog) Price {
	return Price{
		ID: row.ID, PlanID: row.PlanID, PlanName: row.PlanName, Rank: row.Rank,
		Interval: Interval(row.Interval), Amount: money.New(row.Amount, money.Currency(row.Currency)),
	}
}

// announce is the event for a subscription as it is now, with the price it
// has: whoever listens can tell what the change means in money.
func announce(row db.Subscription, p Price) *billingv1.SubscriptionChanged {
	return &billingv1.SubscriptionChanged{
		SubscriptionId: row.ID.String(), PlanId: p.PlanID, PriceId: row.PriceID, Status: row.Status,
		Amount: p.Amount.Amount, Currency: string(p.Amount.Currency), Interval: string(p.Interval),
		CancelAtPeriodEnd: row.CancelAtPeriodEnd, CurrentPeriodEnd: timestamppb.New(row.CurrentPeriodEnd),
		CurrentPeriodStart: timestamppb.New(row.CurrentPeriodStart),
	}
}
