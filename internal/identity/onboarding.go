package identity

import (
	"errors"
	"slices"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// stepping is how a step runs: ten seconds a try, then tried again a second
// later, twice as long after each failure but never more than a minute apart,
// until the deadline. A step that hasn't worked by then isn't going to.
func stepping(deadline time.Duration) workflow.ActivityOptions {
	return workflow.ActivityOptions{
		StartToCloseTimeout:    10 * time.Second,
		ScheduleToCloseTimeout: deadline,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    time.Second,
			BackoffCoefficient: 2,
			MaximumInterval:    time.Minute,
		},
	}
}

// forever is how an undo runs, and every step of closing: like a step, with no
// deadline. A trial left running would bill somebody, so it's tried until it works.
var forever = workflow.ActivityOptions{
	StartToCloseTimeout: 10 * time.Second,
	RetryPolicy: &temporal.RetryPolicy{
		InitialInterval:    time.Second,
		BackoffCoefficient: 2,
		MaximumInterval:    time.Minute,
	},
}

// do runs a step in the service that owns it, from that service's task queue,
// and reads what it returns into out.
func do(ctx workflow.Context, step tenancy.Step, out any, args ...any) error {
	ctx = workflow.WithTaskQueue(ctx, step.Queue)
	return workflow.ExecuteActivity(ctx, step.Name, args...).Get(ctx, out)
}

// Onboarding gets a new organization ready: a step in every service that owns
// a piece of it, in order. A step that fails is tried again until its
// deadline. A step that can't be done undoes every step before it, newest first.
func Onboarding(ctx workflow.Context, org tenancy.Org, deadline time.Duration) (err error) {
	ctx = workflow.WithActivityOptions(ctx, stepping(deadline))
	var undo []tenancy.Step // what undoes each step that's done, newest last
	defer func() {
		if err != nil {
			err = giveUp(ctx, org, undo, err)
		}
	}()
	// notify learns who to write to first, because whatever happens next, it writes.
	if err = do(ctx, tenancy.Learn, nil, org); err != nil {
		return err
	}
	var sub tenancy.Subscription
	if err = do(ctx, tenancy.StartTrial, &sub, org); err != nil {
		return err
	}
	undo = append(undo, tenancy.EndSubscription)
	if err = do(ctx, tenancy.Grant, nil, org, sub); err != nil {
		return err
	}
	undo = append(undo, tenancy.Revoke)
	// The payment provider is somebody else's computer: it gets more time a try.
	provider := workflow.WithStartToCloseTimeout(ctx, 30*time.Second)
	if err = do(provider, tenancy.OpenAccount, nil, org); err != nil {
		return err
	}
	// An email can't be unsent, so the welcome waits until nothing can fail for good.
	if err = do(ctx, tenancy.Welcome, nil, org); err != nil {
		return err
	}
	return do(ctx, tenancy.Activate, nil, org)
}

// giveUp undoes every step that's done, newest first, marks the organization
// failed, and tells its owner. Its context is its own, so it runs even when
// the workflow itself was cancelled.
func giveUp(ctx workflow.Context, org tenancy.Org, undo []tenancy.Step, cause error) error {
	ctx, _ = workflow.NewDisconnectedContext(ctx)
	ctx = workflow.WithActivityOptions(ctx, forever)
	for _, step := range slices.Backward(undo) {
		if err := do(ctx, step, nil, org); err != nil {
			return err
		}
	}
	if err := do(ctx, tenancy.Fail, nil, org, why(cause)); err != nil {
		return err
	}
	if err := do(ctx, tenancy.SetupFailed, nil, org); err != nil {
		return err
	}
	return cause
}

// why is a failed setup's reason, for the table of moves: that a step ran out
// of time, or what it said when it refused.
func why(err error) string {
	var late *temporal.TimeoutError
	var refused *temporal.ApplicationError
	switch {
	case errors.As(err, &late):
		return "setup undone: a step ran out of time"
	case errors.As(err, &refused):
		return "setup undone: " + refused.Message()
	}
	return "setup undone"
}
