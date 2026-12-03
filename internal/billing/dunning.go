package billing

import (
	"slices"
	"time"

	"go.temporal.io/sdk/workflow"
)

// A Schedule is how we go after an invoice that wasn't paid. It's
// configuration: a product picks days, and a demo picks seconds.
type Schedule struct {
	Retries []time.Duration // after a failed try, how long until the next one
	Grace   time.Duration   // from the first failure until the organization is suspended
	GiveUp  time.Duration   // from the suspension until we write the invoice off
}

// What a step of dunning does.
const (
	retry   = "retry"
	suspend = "suspend"
	giveUp  = "give up"
)

// A Step is one thing dunning does, at a moment.
type Step struct {
	At time.Time
	Do string
}

// Steps is the schedule as moments, from the first failure on, in order.
func (p Schedule) Steps(failed time.Time) []Step {
	var steps []Step
	at := failed
	for _, wait := range p.Retries {
		at = at.Add(wait)
		steps = append(steps, Step{at, retry})
	}
	steps = append(steps, Step{failed.Add(p.Grace), suspend})
	steps = append(steps, Step{failed.Add(p.Grace + p.GiveUp), giveUp})
	slices.SortStableFunc(steps, func(a, b Step) int { return a.At.Compare(b.At) })
	return steps
}

// dun goes after an invoice that wasn't paid, a step at a time: it tries again,
// suspends the organization, and in the end gives up. A new way to pay is
// tried at once, and the news of a payment, however late, can end it.
func dun(
	ctx workflow.Context, sub *Snapshot, inv Invoice, changed, payments, methods workflow.ReceiveChannel,
) error {
	var a *Activities
	var plan Schedule
	if err := workflow.ExecuteActivity(ctx, a.Schedule).Get(ctx, &plan); err != nil {
		return err
	}
	steps := plan.Steps(workflow.Now(ctx))
	attempt := 1
	failed := func() error {
		return workflow.ExecuteActivity(ctx, a.Failed, *sub, inv, attempt, steps).Get(ctx, nil)
	}
	if err := failed(); err != nil {
		return err
	}
	// Version 1 hears news while it waits, too: a subscription that has ended,
	// because its organization closed, isn't chased any more. Other news is
	// our own steps coming back, and the next step reads the row anyway.
	hears := workflow.GetVersion(ctx, "ended", workflow.DefaultVersion, 1) == 1
	for len(steps) > 0 && sub.Status == PastDue {
		next := steps[0]
		sleep, wake := workflow.WithCancel(ctx)
		timer := workflow.NewTimerWithOptions(sleep, next.At.Sub(workflow.Now(ctx)),
			workflow.TimerOptions{Summary: next.Do})
		var due, news, method bool
		waiting := workflow.NewSelector(ctx)
		if hears {
			waiting.AddReceive(changed, func(c workflow.ReceiveChannel, _ bool) {
				var news Snapshot
				c.Receive(ctx, &news)
				if news.Status == Canceled {
					*sub = news
				}
			})
		}
		waiting.
			AddFuture(timer, func(workflow.Future) { due = true }).
			AddReceive(payments, func(c workflow.ReceiveChannel, _ bool) {
				var o Outcome
				c.Receive(ctx, &o)
				news = o.Invoice == inv.ID
			}).
			AddReceive(methods, func(c workflow.ReceiveChannel, _ bool) {
				c.Receive(ctx, nil)
				method = true
			}).
			Select(ctx)
		wake()
		var err error
		switch {
		case news:
			err = workflow.ExecuteActivity(ctx, a.Settle, *sub, inv.ID).Get(ctx, sub)
		case method, due && next.Do == retry:
			if !method {
				steps = steps[1:]
			}
			attempt++
			err = workflow.ExecuteActivity(ctx, a.Retry, *sub, inv, attempt).Get(ctx, nil)
			if err == nil {
				err = settle(ctx, sub, inv, payments)
			}
			if err == nil && sub.Status == PastDue {
				err = failed()
			}
		case due && next.Do == suspend:
			steps = steps[1:]
			err = workflow.ExecuteActivity(ctx, a.Suspend, *sub, next.At).Get(ctx, sub)
		case due && next.Do == giveUp:
			steps = steps[1:]
			err = workflow.ExecuteActivity(ctx, a.GiveUp, *sub, inv.ID).Get(ctx, sub)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
