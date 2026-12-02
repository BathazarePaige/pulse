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
)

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
		if err := workflow.ExecuteActivity(ctx, step, sub, workflow.Now(ctx)).Get(ctx, &sub); err != nil {
			return err
		}
		if reminding {
			remind = false // once is enough
			continue
		}
		// A year of periods is plenty of history for one run. The next run
		// starts from what we know now, and on the newest code.
		if periods++; periods >= periodsPerRun && sub.Status != Canceled && changed.Len() == 0 {
			return workflow.NewContinueAsNewError(ctx, Lifecycle, sub)
		}
	}
	return nil
}
