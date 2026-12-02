package money

import (
	"errors"
	"slices"
	"testing"
)

func usd(cents int64) Money { return New(cents, USD) }

func TestAddAndSub(t *testing.T) {
	sum, err := usd(2900).Add(usd(9900))
	if err != nil || sum != usd(12800) {
		t.Fatalf("got %v, %v, want 128.00 USD", sum, err)
	}
	diff, err := usd(6706).Sub(usd(1964))
	if err != nil || diff != usd(4742) || diff.String() != "47.42 USD" {
		t.Fatalf("got %v, %v, want 47.42 USD", diff, err)
	}
	if s := usd(-1965).String(); s != "-19.65 USD" {
		t.Fatalf("got %s, want -19.65 USD", s)
	}
}

// Dollars and euros never add up to anything.
func TestCurrenciesDontMix(t *testing.T) {
	euros := New(2900, "EUR")
	if _, err := usd(2900).Add(euros); !errors.Is(err, ErrCurrency) {
		t.Fatalf("got %v, want ErrCurrency", err)
	}
	if _, err := usd(2900).Sub(euros); !errors.Is(err, ErrCurrency) {
		t.Fatalf("got %v, want ErrCurrency", err)
	}
}

// Every split adds up to what was split, and the cents that are left go to
// the first parts.
func TestAllocate(t *testing.T) {
	tests := []struct {
		name    string
		m       Money
		weights []int64
		want    []int64
	}{
		{"three ways", usd(10000), []int64{1, 1, 1}, []int64{3334, 3333, 3333}},
		{"a 31 day month, 10 days in", usd(2900), []int64{10, 21}, []int64{936, 1964}},
		{"nothing used yet", usd(2900), []int64{0, 31}, []int64{0, 2900}},
		{"a cent never goes to nothing", usd(10), []int64{0, 1, 1, 1}, []int64{0, 4, 3, 3}},
		{"zero", usd(0), []int64{1, 2}, []int64{0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parts, err := tt.m.Allocate(tt.weights...)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, p := range parts {
				got = append(got, p.Amount)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
	if _, err := usd(100).Allocate(0, 0); err == nil {
		t.Fatal("split by nothing, and no error")
	}
}
