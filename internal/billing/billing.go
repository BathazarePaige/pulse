// Package billing decides what each organization pays Pulse for: a catalog of
// plans and prices, and one subscription per organization.
package billing

import (
	"errors"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/money"
)

// An Interval is how often a price is paid.
type Interval string

const (
	Month Interval = "month"
	Year  Interval = "year"
)

// After returns the end of a period of i that starts at t. A period that
// starts on the 31st ends on the last day of a shorter month, not in the
// month after it.
func (i Interval) After(t time.Time) time.Time {
	months := 1
	if i == Year {
		months = 12
	}
	end := t.AddDate(0, months, 0)
	if end.Day() != t.Day() {
		end = end.AddDate(0, 0, -end.Day())
	}
	return end
}

// A Price is what a plan costs, once every interval.
type Price struct {
	ID       string
	PlanID   string
	PlanName string
	Rank     int32 // the plan's: a higher rank is more
	Interval Interval
	Amount   money.Money
}

// A Subscription is what one organization pays for, and where it is in its life.
type Subscription struct {
	ID uuid.UUID
	State
	Price       Price
	Start, End  time.Time // the current period
	TrialEnd    *time.Time
	NextPriceID *string    // a downgrade, waiting for the period to end
	SuspendedAt *time.Time // the organization was suspended for an unpaid invoice
}

var (
	ErrNotFound    = errors.New("no subscription")
	ErrNoSuchPrice = errors.New("no such price on offer")
	ErrSamePrice   = errors.New("that's the price it has")
	ErrOutside     = errors.New("that moment isn't in the current period")
	ErrNoInvoice   = errors.New("no such invoice")
	ErrNoWayToPay  = errors.New("no way to pay yet")
	ErrWrongAmount = errors.New("the amount isn't the invoice's")
)
