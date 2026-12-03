package billing

import (
	"errors"
	"testing"
)

// Every move a subscription may make. Any state and event that isn't in this
// table must be refused.
var allowed = []struct {
	from State
	e    Event
	to   State
}{
	{State{Trialing, false}, TrialConverted, State{Active, false}},
	{State{Trialing, true}, TrialConverted, State{Canceled, false}},
	{State{Trialing, false}, TrialExpired, State{Canceled, false}},
	{State{Trialing, true}, TrialExpired, State{Canceled, false}},
	{State{Trialing, false}, CancelRequested, State{Trialing, true}},
	{State{Trialing, true}, CancelUndone, State{Trialing, false}},

	{State{Active, false}, PaymentSucceeded, State{Active, false}},
	{State{Active, true}, PaymentSucceeded, State{Active, true}},
	{State{Active, false}, PaymentFailed, State{PastDue, false}},
	{State{Active, true}, PaymentFailed, State{PastDue, true}},
	{State{Active, false}, PeriodEnded, State{Active, false}},
	{State{Active, true}, PeriodEnded, State{Canceled, false}},
	{State{Active, false}, CancelRequested, State{Active, true}},
	{State{Active, true}, CancelUndone, State{Active, false}},

	{State{PastDue, false}, PaymentSucceeded, State{Active, false}},
	{State{PastDue, true}, PaymentSucceeded, State{Active, true}},
	{State{PastDue, false}, PaymentFailed, State{PastDue, false}},
	{State{PastDue, true}, PaymentFailed, State{PastDue, true}},
	{State{PastDue, false}, PeriodEnded, State{PastDue, false}},
	{State{PastDue, true}, PeriodEnded, State{Canceled, false}},
	{State{PastDue, false}, CancelRequested, State{PastDue, true}},
	{State{PastDue, true}, CancelUndone, State{PastDue, false}},
	{State{PastDue, false}, GaveUp, State{Canceled, false}},
	{State{PastDue, true}, GaveUp, State{Canceled, false}},

	{State{Trialing, false}, Closed, State{Canceled, false}},
	{State{Trialing, true}, Closed, State{Canceled, false}},
	{State{Active, false}, Closed, State{Canceled, false}},
	{State{Active, true}, Closed, State{Canceled, false}},
	{State{PastDue, false}, Closed, State{Canceled, false}},
	{State{PastDue, true}, Closed, State{Canceled, false}},
}

// Every state a subscription can be in, and every event there is.
var (
	everyState = []State{
		{Trialing, false}, {Trialing, true}, {Active, false}, {Active, true},
		{PastDue, false}, {PastDue, true}, {Canceled, false},
	}
	everyEvent = []Event{
		TrialConverted, TrialExpired, PaymentSucceeded, PaymentFailed,
		CancelRequested, CancelUndone, PeriodEnded, GaveUp, Closed,
	}
)

func TestTransitions(t *testing.T) {
	var moved, refused int
	for _, from := range everyState {
		for _, e := range everyEvent {
			got, err := Next(from, e)
			want, ok := State{}, false
			for _, m := range allowed {
				if m.from == from && m.e == e {
					want, ok = m.to, true
				}
			}
			switch {
			case ok && (err != nil || got != want):
				t.Errorf("%v, %s: got %v, %v, want %v", from, e, got, err, want)
			case !ok && (!errors.Is(err, ErrNotAllowed) || got != from):
				t.Errorf("%v, %s: got %v, %v, want it refused", from, e, got, err)
			case ok:
				moved++
			default:
				refused++
			}
		}
	}
	t.Logf("%d moves allowed, %d refused", moved, refused)
}
