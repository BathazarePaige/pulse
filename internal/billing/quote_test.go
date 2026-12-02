package billing

import (
	"errors"
	"testing"
	"time"

	"github.com/dev-marker/pulse/internal/platform/money"
)

// The prices the tests move between.
var (
	pro      = Price{ID: "pro-monthly", PlanName: "Pro", Rank: 2, Interval: Month, Amount: usd(2900)}
	proYear  = Price{ID: "pro-yearly", PlanName: "Pro", Rank: 2, Interval: Year, Amount: usd(29000)}
	business = Price{ID: "biz-monthly", PlanName: "Business", Rank: 3, Interval: Month, Amount: usd(9900)}
)

func usd(cents int64) money.Money { return money.New(cents, money.USD) }

// on is a subscription to price, in status, for the month that starts on start.
func on(price Price, status Status, start time.Time) Subscription {
	return Subscription{State: State{Status: status}, Price: price, Start: start, End: Month.After(start)}
}

func TestQuote(t *testing.T) {
	dec1 := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	feb1 := time.Date(2027, time.February, 1, 0, 0, 0, 0, time.UTC)
	dec11, feb11 := dec1.AddDate(0, 0, 10), feb1.AddDate(0, 0, 10)
	december, february := on(pro, Active, dec1), on(pro, Active, feb1)

	tests := []struct {
		name           string
		sub            Subscription
		to             Price
		at             time.Time
		credit, charge int64
		later          bool // it waits for the period to end
		err            error
	}{
		{"up, 10 days into December", december, business, dec11, 1964, 6706, false, nil},
		{"up, 10 days into February", february, business, feb11, 1864, 6364, false, nil},
		{"up, in the first second", december, business, dec1, 2900, 9900, false, nil},
		{"up, in the last second", december, business, december.End.Add(-time.Second), 0, 0, false, nil},
		{"a month to a year", december, proYear, dec11, 1964, 29000, false, nil},
		{"down", on(business, Active, dec1), pro, dec11, 0, 0, true, nil},
		{"up, in a trial", on(pro, Trialing, dec1), business, dec11, 0, 0, false, nil},
		{"the price it has", december, pro, dec11, 0, 0, false, ErrSamePrice},
		{"after the period", december, business, december.End, 0, 0, false, ErrOutside},
		{"canceled", on(pro, Canceled, dec1), business, dec11, 0, 0, false, ErrNotAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := Quote(tt.sub, tt.to, tt.at)
			if !errors.Is(err, tt.err) {
				t.Fatalf("got %v, want %v", err, tt.err)
			}
			if err != nil {
				return
			}
			if c.Credit != usd(tt.credit) || c.Charge != usd(tt.charge) {
				t.Fatalf("got a credit of %v and a charge of %v, want %v and %v",
					c.Credit, c.Charge, usd(tt.credit), usd(tt.charge))
			}
			if later := c.At.After(tt.at); later != tt.later {
				t.Fatalf("it happens at %v: later is %v, want %v", c.At, later, tt.later)
			}
		})
	}
}

// A month from the 31st of January is the last day of February, and a year
// from the 29th of February is the 28th.
func TestIntervalAfter(t *testing.T) {
	jan31 := time.Date(2027, time.January, 31, 9, 0, 0, 0, time.UTC)
	if got := Month.After(jan31); !got.Equal(time.Date(2027, time.February, 28, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("a month after January 31 is %v", got)
	}
	leap := time.Date(2028, time.February, 29, 9, 0, 0, 0, time.UTC)
	if got := Year.After(leap); !got.Equal(time.Date(2029, time.February, 28, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("a year after February 29 is %v", got)
	}
}
