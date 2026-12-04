package analytics

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// monday is a Monday morning, when the schedule starts a run.
var monday = time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)

// reports is a test environment where every step of a report works, and
// notify can't send for the first few tries. It returns what was sent.
func reports(
	t *testing.T, orgs []uuid.UUID, down int,
) (*testsuite.TestWorkflowEnvironment, *[]tenancy.Week) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetStartTime(monday)
	env.RegisterWorkflow(Week)
	on := func(step tenancy.Step, fn any) {
		env.RegisterActivityWithOptions(fn, activity.RegisterOptions{Name: step.Name})
	}
	on(tenancy.Reportable, func(_ context.Context, after uuid.UUID, n int) ([]uuid.UUID, error) {
		i, _ := slices.BinarySearchFunc(orgs, after, func(a, b uuid.UUID) int { return a.Compare(b) })
		if i < len(orgs) && orgs[i] == after {
			i++
		}
		return orgs[i:min(i+n, len(orgs))], nil
	})
	on(tenancy.MonitorNames, func(context.Context, uuid.UUID) (map[string]string, error) {
		return map[string]string{}, nil
	})
	on(tenancy.WriteWeek, func(_ context.Context, org uuid.UUID, from time.Time, _ map[string]string) (
		tenancy.Week, error) {
		return tenancy.Week{Org: org, From: from, To: from.AddDate(0, 0, 7),
			Monitors: []tenancy.MonitorWeek{{Name: "Shop"}}}, nil
	})
	sent := new([]tenancy.Week)
	var mu sync.Mutex // reports go out side by side
	on(tenancy.MailWeek, func(_ context.Context, w tenancy.Week) error {
		mu.Lock()
		defer mu.Unlock()
		if down > 0 {
			down--
			return errors.New("notify is away")
		}
		*sent = append(*sent, w)
		return nil
	})
	return env, sent
}

// Monday's run sends each organization the week before, Monday to Monday.
// Notify is away for the first tries, and the report still goes: the
// retries' waits are skipped, not slept.
func TestEveryOrganizationGetsLastWeek(t *testing.T) {
	org := uuid.NewV7()
	env, sent := reports(t, []uuid.UUID{org}, 3)
	env.ExecuteWorkflow(Week, org, lastWeek(monday))
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	last := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	week := *sent
	if len(week) != 1 || !week[0].From.Equal(last) || !week[0].To.Equal(monday.Truncate(24*time.Hour)) {
		t.Fatalf("sent %+v, want the week from %s", *sent, last)
	}
	if waited := env.Now().Sub(monday); waited < 7*time.Second {
		t.Fatalf("the retries took %s, want the backoff of three tries", waited)
	}
}

// A run starts a workflow per organization, a page at a time, and continues
// as a new run after a full page, from the last one it started.
func TestReportsStartAPageAtATime(t *testing.T) {
	orgs := make([]uuid.UUID, page+3)
	for i := range orgs {
		orgs[i] = uuid.NewV7()
	}
	env, _ := reports(t, orgs, 0)
	var started []string
	var mu sync.Mutex
	listen := func(info *workflow.Info, _ workflow.Context, _ converter.EncodedValues) {
		mu.Lock()
		defer mu.Unlock()
		started = append(started, info.WorkflowExecution.ID)
	}
	env.SetOnChildWorkflowStartedListener(listen)
	env.ExecuteWorkflow(Weekly, tenancy.WeeklyRun{})
	var next *workflow.ContinueAsNewError
	if err := env.GetWorkflowError(); !errors.As(err, &next) {
		t.Fatalf("a full page ended with %v, want a new run", err)
	}
	week := lastWeek(monday)
	if len(started) != page || started[0] != tenancy.WeekID(orgs[0], week) {
		t.Fatalf("started %d reports, the first %v", len(started), started[:min(1, len(started))])
	}
}

func TestLastWeek(t *testing.T) {
	for _, at := range []time.Time{monday, monday.Add(70 * time.Hour), monday.AddDate(0, 0, 6)} {
		if got, want := lastWeek(at), time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
			t.Errorf("lastWeek(%s) = %s, want %s", at, got, want)
		}
	}
}
