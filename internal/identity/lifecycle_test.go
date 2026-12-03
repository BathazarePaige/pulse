package identity

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

const days = 24 * time.Hour

// world plays every service's steps, and writes down the order they ran in.
// A step in fails fails every time; one in flaky fails that many times first.
type world struct {
	ran   []string
	fails map[string]error
	flaky map[string]int
}

// try is one run of a step: written down, and failed when the test says so.
func (w *world) try(name string) error {
	if w.flaky[name] > 0 {
		w.flaky[name]--
		return errors.New(name + ": not right now")
	}
	if err := w.fails[name]; err != nil {
		return err
	}
	w.ran = append(w.ran, name)
	return nil
}

// env is a workflow test environment with the world's steps on it, each
// under its real name. Time in it is skipped, not waited for.
func (w *world) env() *testsuite.TestWorkflowEnvironment {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	name := func(s tenancy.Step) activity.RegisterOptions { return activity.RegisterOptions{Name: s.Name} }
	for _, s := range []tenancy.Step{
		tenancy.Activate, tenancy.SignOut, tenancy.Reopen, tenancy.Expire, tenancy.OpenAccount,
		tenancy.Revoke, tenancy.Learn, tenancy.Welcome, tenancy.SetupFailed, tenancy.DisableEndpoints,
		tenancy.EnableEndpoints, tenancy.StopMonitors, tenancy.StartMonitors,
	} {
		env.RegisterActivityWithOptions(func(context.Context, tenancy.Org) error {
			return w.try(s.Name)
		}, name(s))
	}
	for _, s := range []tenancy.Step{
		tenancy.Fail, tenancy.Closing, tenancy.Close, tenancy.Goodbye, tenancy.Grant,
		tenancy.ResumeSubscription,
	} {
		env.RegisterActivityWithOptions(func(context.Context, tenancy.Org, any) error {
			return w.try(s.Name)
		}, name(s))
	}
	for _, s := range []tenancy.Step{tenancy.StartTrial, tenancy.EndSubscription} {
		env.RegisterActivityWithOptions(func(context.Context, tenancy.Org) (tenancy.Subscription, error) {
			return tenancy.Subscription{Plan: "pro", Status: "trialing"}, w.try(s.Name)
		}, name(s))
	}
	return env
}

var acme = tenancy.Org{ID: uuid.NewV7(), Name: "Acme Inc", Slug: "acme", Email: "ada@acme.test"}

// Every step, in order, in the service that owns it.
func TestOnboarding(t *testing.T) {
	w := &world{}
	env := w.env()
	env.ExecuteWorkflow(Onboarding, acme, time.Hour)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	want := []string{"notify.Learn", "billing.StartTrial", "entitlements.Grant", "billing.OpenAccount",
		"notify.Welcome", "identity.Activate"}
	if !slices.Equal(w.ran, want) {
		t.Fatalf("ran %v, want %v", w.ran, want)
	}
}

// Billing is away for a while: its step fails, is tried again, and the
// setup finishes as if nothing happened.
func TestOnboardingWaits(t *testing.T) {
	w := &world{flaky: map[string]int{"billing.StartTrial": 6}}
	env := w.env()
	env.ExecuteWorkflow(Onboarding, acme, time.Hour)
	if err := env.GetWorkflowError(); err != nil || w.ran[len(w.ran)-1] != "identity.Activate" {
		t.Fatalf("ran %v, %v", w.ran, err)
	}
}

// A step that never works is tried until its next try wouldn't fit in its
// deadline, two minutes here. Then every step before it is undone, newest
// first, the organization is marked failed, and its owner is told.
func TestOnboardingUndoes(t *testing.T) {
	w := &world{fails: map[string]error{"billing.OpenAccount": errors.New("the provider is down")}}
	env := w.env()
	start := env.Now()
	env.ExecuteWorkflow(Onboarding, acme, 2*time.Minute)
	if env.GetWorkflowError() == nil {
		t.Fatal("the setup worked")
	}
	want := []string{"notify.Learn", "billing.StartTrial", "entitlements.Grant",
		"entitlements.Revoke", "billing.EndSubscription", "identity.Fail", "notify.SetupFailed"}
	if !slices.Equal(w.ran, want) {
		t.Fatalf("ran %v, want %v", w.ran, want)
	}
	if took := env.Now().Sub(start); took < time.Minute || took > 2*time.Minute {
		t.Fatalf("gave up after %v, want it near its deadline", took)
	}
}

// A refusal that says it's final is undone at once: no waiting for the deadline.
func TestOnboardingRefused(t *testing.T) {
	refused := temporal.NewNonRetryableApplicationError("customer refused", "refused", nil)
	w := &world{fails: map[string]error{"billing.OpenAccount": refused}}
	env := w.env()
	start := env.Now()
	env.ExecuteWorkflow(Onboarding, acme, time.Hour)
	if took := env.Now().Sub(start); env.GetWorkflowError() == nil || took > time.Minute {
		t.Fatalf("took %v, %v", took, env.GetWorkflowError())
	}
	if last := w.ran[len(w.ran)-1]; last != "notify.SetupFailed" {
		t.Fatalf("ran %v", w.ran)
	}
}

// Closed, and nobody comes back: a month on the timer, skipped in an
// instant, and the organization's data is due for deletion.
func TestOffboardingRunsOut(t *testing.T) {
	w := &world{}
	env := w.env()
	start := env.Now()
	env.ExecuteWorkflow(Offboarding, acme, "closed by an owner", 30*days)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	want := []string{"identity.Closing", "billing.EndSubscription", "monitor.StopMonitors",
		"notify.DisableEndpoints", "identity.SignOut", "notify.Goodbye", "identity.Close", "identity.Expire"}
	if !slices.Equal(w.ran, want) {
		t.Fatalf("ran %v, want %v", w.ran, want)
	}
	if kept := env.Now().Sub(start); kept < 30*days {
		t.Fatalf("expired after %v, want thirty days", kept)
	}
}

// Brought back on day three: the way back up, and nothing expires.
func TestOffboardingReopens(t *testing.T) {
	w := &world{}
	env := w.env()
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(tenancy.SignalReopen, nil) }, 3*days)
	env.ExecuteWorkflow(Offboarding, acme, "closed by an owner", 30*days)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	back := w.ran[len(w.ran)-4:]
	want := []string{"billing.ResumeSubscription", "monitor.StartMonitors", "notify.EnableEndpoints",
		"identity.Reopen"}
	if !slices.Equal(back, want) || slices.Contains(w.ran, "identity.Expire") {
		t.Fatalf("ran %v", w.ran)
	}
}
