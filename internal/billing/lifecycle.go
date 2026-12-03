package billing

import (
	"time"
	"uuid"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// What the rest of the world calls the subscription workflow's parts.
const (
	TaskQueue     = "billing" // where billing's workers wait for work
	SignalChanged = "changed" // the subscription changed, and here it is now
	QueryStory    = "story"   // where the subscription is in its story
	SignalPayment = "payment" // how an invoice's payment went
	SignalMethod  = "method"  // a new way to pay, while an invoice is unpaid
	SignalUsage   = "usage"   // a period's usage is counted, and charged
)

// An Outcome is the news of how an invoice's payment went.
type Outcome struct {
	Invoice uuid.UUID
	Paid    bool
	Reason  string
}

// paymentWait is how long we wait to hear how a charge went. A card answers
// in seconds: an hour of silence means something is wrong.
const paymentWait = time.Hour

// usageWait is how long an invoice waits for the usage of the period that has
// just ended. Metering counts it an hour after the end: two hours of silence
// means something is wrong, and the usage rides on the next invoice instead.
const usageWait = 2 * time.Hour

// A Snapshot is a subscription as its workflow knows it: whose it is, where
// it is in its life, and when its trial or its period ends.
type Snapshot struct {
	Tenant, ID uuid.UUID
	State
	Price string
	End   time.Time
}

// WorkflowID is the ID of a subscription's one workflow. The tenant is in it,
// so a list of workflows says whose each one is.
func WorkflowID(s Snapshot) string {
	return "subscription/" + s.Tenant.String() + "/" + s.ID.String()
}

// Every activity gets ten seconds a try, plenty for one transaction. A try
// that fails is tried again a second later, then twice as long after each
// failure, but never more than a minute apart, and never given up on.
var tries = workflow.ActivityOptions{
	StartToCloseTimeout: 10 * time.Second,
	RetryPolicy: &temporal.RetryPolicy{
		InitialInterval:    time.Second,
		BackoffCoefficient: 2,
		MaximumInterval:    time.Minute,
	},
}

// periodsPerRun is how many periods one run of the workflow keeps in its
// history: a year of a monthly plan.
const periodsPerRun = 12

// Lifecycle is the story of one subscription, as one durable workflow. It
// sleeps until the trial ends, and then until each period ends, until the
// subscription is canceled. It only decides: activities change the world.
func Lifecycle(ctx workflow.Context, sub Snapshot) error {
	err := workflow.SetQueryHandler(ctx, QueryStory, func() (Snapshot, error) { return sub, nil })
	if err != nil {
		return err
	}
	changed := workflow.GetSignalChannel(ctx, SignalChanged)
	payments := workflow.GetSignalChannel(ctx, SignalPayment)
	methods := workflow.GetSignalChannel(ctx, SignalMethod)
	usage := workflow.GetSignalChannel(ctx, SignalUsage)
	ctx = workflow.WithActivityOptions(ctx, tries)
	var a *Activities
	// Version 1 reminds a trial three days before it ends. A workflow that
	// started before version 1 never gets a reminder.
	remind := workflow.GetVersion(ctx, "trial-reminder", workflow.DefaultVersion, 1) == 1
	for periods := 0; sub.Status != Canceled; {
		// News first: what's true now replaces what we knew.
		if changed.ReceiveAsync(&sub) {
			continue
		}
		// The trial or a period: what we wait for, and what's due when it ends.
		what, step, end := "period end", a.Renew, sub.End
		if sub.Status == Trialing {
			what, step = "trial end", a.EndTrial
		}
		reminding := remind && sub.Status == Trialing
		if reminding {
			what, step, end = "trial reminder", a.RemindTrial, end.Add(-3*24*time.Hour)
		}
		// Sleep until then, unless news comes first.
		sleep, wake := workflow.WithCancel(ctx)
		until := end.Sub(workflow.Now(ctx))
		timer := workflow.NewTimerWithOptions(sleep, until, workflow.TimerOptions{Summary: what})
		ended := false
		workflow.NewSelector(ctx).
			AddFuture(timer, func(workflow.Future) { ended = true }).
			AddReceive(changed, func(c workflow.ReceiveChannel, _ bool) { c.Receive(ctx, &sub) }).
			Select(ctx)
		wake() // a timer we've stopped waiting for is canceled
		if !ended {
			continue
		}
		was := sub.End
		if err := workflow.ExecuteActivity(ctx, step, sub, workflow.Now(ctx)).Get(ctx, &sub); err != nil {
			return err
		}
		if reminding {
			remind = false // once is enough
			continue
		}
		// Version 1 waits for the usage of the period that has just ended, so
		// what went over its allowance is on this period's invoice.
		if what == "period end" && sub.Status != Canceled &&
			workflow.GetVersion(ctx, "usage", workflow.DefaultVersion, 1) == 1 {
			awaitUsage(ctx, usage, was)
		}
		// Version 1 bills every period that starts, and waits to hear how it went.
		if sub.Status != Canceled && workflow.GetVersion(ctx, "payments", workflow.DefaultVersion, 1) == 1 {
			if err := collect(ctx, &sub, changed, payments, methods); err != nil {
				return err
			}
		}
		// A year of periods is plenty of history for one run. The next run
		// starts from what we know now, and on the newest code.
		if periods++; periods >= periodsPerRun && sub.Status != Canceled && changed.Len() == 0 {
			return workflow.NewContinueAsNewError(ctx, Lifecycle, sub)
		}
	}
	return nil
}

// awaitUsage waits for the news that the period that ended at end is counted,
// or for usageWait, whichever comes first. News of another period is old news.
func awaitUsage(ctx workflow.Context, usage workflow.ReceiveChannel, end time.Time) {
	wait, stop := workflow.WithCancel(ctx)
	deadline := workflow.NewTimerWithOptions(wait, usageWait, workflow.TimerOptions{Summary: "usage"})
	for heard := false; !heard; {
		workflow.NewSelector(ctx).
			AddFuture(deadline, func(workflow.Future) { heard = true }).
			AddReceive(usage, func(c workflow.ReceiveChannel, _ bool) {
				var counted time.Time
				c.Receive(ctx, &counted)
				heard = counted.Equal(end)
			}).
			Select(ctx)
	}
	stop() // a deadline we no longer wait for is canceled
}

// collect bills the period that has just started: an invoice, a charge for it,
// and the news of how the charge went. When it isn't paid, dunning takes over.
func collect(ctx workflow.Context, sub *Snapshot, changed, payments, methods workflow.ReceiveChannel) error {
	var a *Activities
	var inv Invoice
	if err := workflow.ExecuteActivity(ctx, a.Invoice, *sub).Get(ctx, &inv); err != nil {
		return err
	}
	if inv.Status != Open {
		return nil // nothing owed, or nothing to pay
	}
	if err := workflow.ExecuteActivity(ctx, a.Charge, *sub, inv).Get(ctx, nil); err != nil {
		return err
	}
	if err := settle(ctx, sub, inv, payments); err != nil {
		return err
	}
	// Version 1 goes after an invoice that wasn't paid. A workflow that
	// settled before version 1 never does.
	if sub.Status == PastDue && workflow.GetVersion(ctx, "dunning", workflow.DefaultVersion, 1) == 1 {
		return dun(ctx, sub, inv, changed, payments, methods)
	}
	return nil
}

// settle waits for the news of how a charge of inv went, or an hour without
// any. Either way, Settle looks at the invoice itself, and moves sub on.
func settle(ctx workflow.Context, sub *Snapshot, inv Invoice, payments workflow.ReceiveChannel) error {
	var a *Activities
	wait, stop := workflow.WithCancel(ctx)
	deadline := workflow.NewTimerWithOptions(wait, paymentWait, workflow.TimerOptions{Summary: "payment"})
	for heard := false; !heard; {
		workflow.NewSelector(ctx).
			AddFuture(deadline, func(workflow.Future) { heard = true }).
			AddReceive(payments, func(c workflow.ReceiveChannel, _ bool) {
				var news Outcome
				c.Receive(ctx, &news)
				heard = news.Invoice == inv.ID
			}).
			Select(ctx)
	}
	stop() // a deadline we no longer wait for is canceled
	return workflow.ExecuteActivity(ctx, a.Settle, *sub, inv.ID).Get(ctx, sub)
}
