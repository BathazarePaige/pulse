package billing

import (
	"errors"
	"fmt"
)

// A Status is where a subscription is in its life.
type Status string

const (
	Trialing Status = "trialing"
	Active   Status = "active"
	PastDue  Status = "past_due"
	Canceled Status = "canceled"
)

// An Event is something that happens to a subscription.
type Event string

const (
	TrialConverted   Event = "trial converted" // the trial ended, and there's a way to pay
	TrialExpired     Event = "trial expired"   // the trial ended, and there's no way to pay
	PaymentSucceeded Event = "payment succeeded"
	PaymentFailed    Event = "payment failed"
	CancelRequested  Event = "cancel requested" // stop when the period ends
	CancelUndone     Event = "cancel undone"    // keep going after all
	PeriodEnded      Event = "period ended"
	GaveUp           Event = "gave up" // nobody paid, and we stopped trying
	Closed           Event = "closed"  // the organization closed: it ends now
)

// State is the part of a subscription that events move.
type State struct {
	Status      Status
	CancelAtEnd bool // it stops when the period ends
}

// String is how a state reads in an error, like "active and canceling".
func (s State) String() string {
	if s.CancelAtEnd {
		return string(s.Status) + " and canceling"
	}
	return string(s.Status)
}

// ErrNotAllowed is an event that can't happen to a subscription in its state.
var ErrNotAllowed = errors.New("not allowed")

// moves is where each event takes each status. A move that isn't here isn't allowed.
var moves = map[Status]map[Event]Status{
	Trialing: {TrialConverted: Active, TrialExpired: Canceled, Closed: Canceled},
	Active:   {PaymentSucceeded: Active, PaymentFailed: PastDue, PeriodEnded: Active, Closed: Canceled},
	PastDue: {
		PaymentSucceeded: Active, PaymentFailed: PastDue, PeriodEnded: PastDue, GaveUp: Canceled,
		Closed: Canceled,
	},
}

// Next returns the state that e moves s to, or ErrNotAllowed. Nothing else in
// Pulse decides a subscription's status.
func Next(s State, e Event) (State, error) {
	refused := fmt.Errorf("%w: %s, while %s", ErrNotAllowed, e, s)
	if s.Status == Canceled {
		return s, refused
	}
	switch e {
	case CancelRequested:
		if s.CancelAtEnd {
			return s, refused
		}
		s.CancelAtEnd = true
		return s, nil
	case CancelUndone:
		if !s.CancelAtEnd {
			return s, refused
		}
		s.CancelAtEnd = false
		return s, nil
	}
	to, ok := moves[s.Status][e]
	if !ok {
		return s, refused
	}
	if to == Canceled || s.CancelAtEnd && (e == TrialConverted || e == PeriodEnded) {
		return State{Status: Canceled}, nil
	}
	return State{Status: to, CancelAtEnd: s.CancelAtEnd}, nil
}
