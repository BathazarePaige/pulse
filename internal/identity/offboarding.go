package identity

import (
	"time"

	"go.temporal.io/sdk/workflow"

	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// Offboarding closes an organization: a step in every service, to stop what it
// does for it. Then it's kept for a grace period, on a durable timer, and an
// owner can bring it back. When the timer ends, its data is due for deletion.
// Closing only goes forward, so every step is tried until it works.
func Offboarding(ctx workflow.Context, org tenancy.Org, why string, grace time.Duration) error {
	ctx = workflow.WithActivityOptions(ctx, forever)
	reopen := workflow.GetSignalChannel(ctx, tenancy.SignalReopen)
	if err := do(ctx, tenancy.Closing, nil, org, why); err != nil {
		return err
	}
	// What the subscription was, kept in the history, for the way back.
	var was tenancy.Subscription
	if err := do(ctx, tenancy.EndSubscription, &was, org); err != nil {
		return err
	}
	for _, step := range []tenancy.Step{tenancy.StopMonitors, tenancy.DisableEndpoints, tenancy.SignOut} {
		if err := do(ctx, step, nil, org); err != nil {
			return err
		}
	}
	until := workflow.Now(ctx).Add(grace)
	if err := do(ctx, tenancy.Goodbye, nil, org, until); err != nil {
		return err
	}
	if err := do(ctx, tenancy.Close, nil, org, until); err != nil {
		return err
	}
	// The grace period. The timer lives on the Temporal server, not in this process.
	wait, stop := workflow.WithCancel(ctx)
	timer := workflow.NewTimerWithOptions(wait, grace, workflow.TimerOptions{Summary: "grace period"})
	back := false
	workflow.NewSelector(ctx).
		AddFuture(timer, func(workflow.Future) {}).
		AddReceive(reopen, func(c workflow.ReceiveChannel, _ bool) {
			c.Receive(ctx, nil)
			back = true
		}).
		Select(ctx)
	stop() // a timer we stopped waiting for is canceled
	if !back {
		return do(ctx, tenancy.Expire, nil, org)
	}
	// The way back up: the same steps, the other way round.
	if err := do(ctx, tenancy.ResumeSubscription, nil, org, was); err != nil {
		return err
	}
	for _, step := range []tenancy.Step{tenancy.StartMonitors, tenancy.EnableEndpoints} {
		if err := do(ctx, step, nil, org); err != nil {
			return err
		}
	}
	return do(ctx, tenancy.Reopen, nil, org)
}
