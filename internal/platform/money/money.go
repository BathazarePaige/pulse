// Package money is an amount of money: a whole number of the currency's
// smallest unit, and the currency it's in. Never a float.
package money

import (
	"errors"
	"fmt"
	"math"
)

// A Currency is an ISO 4217 code, like USD.
type Currency string

// USD is the only currency Pulse sells in, for now.
const USD Currency = "USD"

// Money is an amount in minor units: cents, for USD.
type Money struct {
	Amount   int64
	Currency Currency
}

// New returns amount minor units of currency c.
func New(amount int64, c Currency) Money {
	return Money{Amount: amount, Currency: c}
}

// ErrCurrency means two amounts in different currencies met.
var ErrCurrency = errors.New("money: different currencies")

// Add returns m plus o. Two currencies can't be added.
func (m Money) Add(o Money) (Money, error) {
	if m.Currency != o.Currency {
		return Money{}, fmt.Errorf("%w: %s and %s", ErrCurrency, m.Currency, o.Currency)
	}
	return New(m.Amount+o.Amount, m.Currency), nil
}

// Sub returns m minus o.
func (m Money) Sub(o Money) (Money, error) {
	return m.Add(New(-o.Amount, o.Currency))
}

// ErrOverflow is an amount too big to hold.
var ErrOverflow = errors.New("money: too big to hold")

// Times returns m, n times over. It's exact: an amount too big to hold is an
// error, and never a number that wrapped around.
func (m Money) Times(n int64) (Money, error) {
	if n < 0 || n > 0 && (m.Amount > math.MaxInt64/n || m.Amount < math.MinInt64/n) {
		return Money{}, fmt.Errorf("%w: %d times %d", ErrOverflow, m.Amount, n)
	}
	return New(m.Amount*n, m.Currency), nil
}

// Allocate splits m into parts in proportion to weights, and it's the only
// place in Pulse where money is rounded. Every part is rounded down, and the
// cents that are left go one each to the first parts, so the parts always add
// up to m exactly.
func (m Money) Allocate(weights ...int64) ([]Money, error) {
	var total int64
	for _, w := range weights {
		if w < 0 {
			return nil, errors.New("money: a negative weight")
		}
		total += w
	}
	if m.Amount < 0 || total == 0 {
		return nil, errors.New("money: a negative amount, or no weight at all")
	}
	parts := make([]Money, len(weights))
	left := m.Amount
	for i, w := range weights {
		parts[i] = New(m.Amount*w/total, m.Currency)
		left -= parts[i].Amount
	}
	for i := 0; left > 0; i++ {
		if weights[i] > 0 {
			parts[i].Amount++
			left--
		}
	}
	return parts, nil
}

// String is m the way a person reads it, like 19.64 USD. Every currency we
// sell in has two decimals.
func (m Money) String() string {
	sign, a := "", m.Amount
	if a < 0 {
		sign, a = "-", -a
	}
	return fmt.Sprintf("%s%d.%02d %s", sign, a/100, a%100, m.Currency)
}
