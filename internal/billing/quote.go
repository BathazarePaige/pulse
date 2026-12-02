package billing

import (
	"fmt"
	"time"

	"github.com/dev-marker/pulse/internal/platform/money"
)

// A Change is what moving a subscription to another price does.
type Change struct {
	To     Price
	At     time.Time   // when it happens: now, or when the period ends
	Credit money.Money // back, for the part of the old price that's left
	Charge money.Money // owed, for the new price until the period ends
	End    time.Time   // the end of the period, after the change
}

// Total is what the change costs: the charge, minus the credit.
func (c Change) Total() (money.Money, error) {
	return c.Charge.Sub(c.Credit)
}

// Quote says what moving sub to the price to costs at the moment at. A move up
// happens at once, and the time that's left is prorated. A move down waits
// until the period ends, because the customer has paid for this one.
func Quote(sub Subscription, to Price, at time.Time) (Change, error) {
	from := sub.Price
	switch {
	case sub.Status == Canceled:
		return Change{}, fmt.Errorf("%w: a new price, while canceled", ErrNotAllowed)
	case from.ID == to.ID:
		return Change{}, ErrSamePrice
	case from.Amount.Currency != to.Amount.Currency:
		return Change{}, money.ErrCurrency
	case at.Before(sub.Start) || !at.Before(sub.End):
		return Change{}, ErrOutside
	}
	zero := money.New(0, to.Amount.Currency)
	c := Change{To: to, At: at, Credit: zero, Charge: zero, End: sub.End}
	switch {
	case sub.Status == Trialing:
		return c, nil // a trial costs nothing, whatever it's a trial of
	case !up(from, to):
		c.At = sub.End
		return c, nil
	}

	// Split both prices at this moment. The time that's gone comes first, so a
	// cent that can't be split stays with it, on both sides.
	used, left := seconds(at.Sub(sub.Start)), seconds(sub.End.Sub(at))
	back, err := from.Amount.Allocate(used, left)
	if err != nil {
		return Change{}, err
	}
	c.Credit = back[1]
	if to.Interval != from.Interval {
		// A new interval is a new period, from now, at the full price.
		c.Charge, c.End = to.Amount, to.Interval.After(at)
		return c, nil
	}
	owed, err := to.Amount.Allocate(used, left)
	if err != nil {
		return Change{}, err
	}
	c.Charge = owed[1]
	return c, nil
}

// up reports whether moving from one price to another is a move up: a plan of
// a higher rank, or the same plan paid for a year instead of a month.
func up(from, to Price) bool {
	if from.Rank != to.Rank {
		return to.Rank > from.Rank
	}
	return from.Interval == Month && to.Interval == Year
}

func seconds(d time.Duration) int64 {
	return int64(d / time.Second)
}
