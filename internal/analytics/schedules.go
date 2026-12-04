package analytics

import (
	"context"
	"errors"
	"time"
	"uuid"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// Queue is where analytics' worker takes its workflows and steps.
const Queue = "analytics"

// A schedule is a workflow Temporal starts on a calendar.
type schedule struct {
	id       string
	cron     string
	workflow any
	args     []any
}

// schedules is every report that goes out on its own: each customer's week
// at six on Monday morning, UTC, and Pulse's own numbers an hour later.
var schedules = []schedule{
	{id: "weekly-reports", cron: "0 6 * * 1", workflow: Weekly, args: []any{tenancy.WeeklyRun{}}},
	{id: "founders-numbers", cron: "0 7 * * 1", workflow: Founders},
}

// Schedule makes sure every schedule is in Temporal, as written here. Each
// copy of analytics does it as it starts, and there's still one of each.
func Schedule(ctx context.Context, c client.Client) error {
	for _, s := range schedules {
		spec := client.ScheduleSpec{CronExpressions: []string{s.cron}}
		_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
			ID:   s.id,
			Spec: spec,
			Action: &client.ScheduleWorkflowAction{
				ID: s.id, Workflow: s.workflow, Args: s.args, TaskQueue: Queue,
			},
			Overlap:       enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
			CatchupWindow: 24 * time.Hour,
		})
		if errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
			err = c.ScheduleClient().GetHandle(ctx, s.id).Update(ctx, client.ScheduleUpdateOptions{
				DoUpdate: func(in client.ScheduleUpdateInput) (*client.ScheduleUpdate, error) {
					in.Description.Schedule.Spec = &spec
					return &client.ScheduleUpdate{Schedule: &in.Description.Schedule}, nil
				},
			})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// patient is how a report's steps run: tried again and again for an hour.
var patient = workflow.ActivityOptions{
	StartToCloseTimeout:    time.Minute,
	ScheduleToCloseTimeout: time.Hour,
	RetryPolicy: &temporal.RetryPolicy{
		InitialInterval: time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute,
	},
}

// do runs a step in the service that owns it, and reads what it returns into out.
func do(ctx workflow.Context, step tenancy.Step, out any, args ...any) error {
	ctx = workflow.WithTaskQueue(workflow.WithActivityOptions(ctx, patient), step.Queue)
	return workflow.ExecuteActivity(ctx, step.Name, args...).Get(ctx, out)
}

// page is how many organizations one run of Weekly starts before it
// continues as a new run, so its history never grows long.
const page = 100

// Weekly sends every customer last week's report: a workflow per
// organization, started a page at a time. One customer's report that fails
// is retried on its own, and holds nobody else's back.
func Weekly(ctx workflow.Context, run tenancy.WeeklyRun) error {
	if run.Week.IsZero() {
		run.Week = lastWeek(scheduled(ctx))
	}
	var orgs []uuid.UUID
	if err := do(ctx, tenancy.Reportable, &orgs, run.After, page); err != nil {
		return err
	}
	for _, org := range orgs {
		child := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{
			WorkflowID:        tenancy.WeekID(org, run.Week),
			ParentClosePolicy: enumspb.PARENT_CLOSE_POLICY_ABANDON,
		})
		started := workflow.ExecuteChildWorkflow(child, Week, org, run.Week)
		err := started.GetChildWorkflowExecution().Get(ctx, nil)
		if err != nil && !temporal.IsWorkflowExecutionAlreadyStartedError(err) {
			return err
		}
	}
	if len(orgs) == page {
		next := tenancy.WeeklyRun{Week: run.Week, After: orgs[len(orgs)-1]}
		return workflow.NewContinueAsNewError(ctx, Weekly, next)
	}
	return nil
}

// Week is one organization's report for the week that starts on week: its
// monitors' names, the numbers and a CSV of them, and the email.
func Week(ctx workflow.Context, org uuid.UUID, week time.Time) error {
	var names map[string]string
	if err := do(ctx, tenancy.MonitorNames, &names, org); err != nil {
		return err
	}
	var report tenancy.Week
	if err := do(ctx, tenancy.WriteWeek, &report, org, week, names); err != nil {
		return err
	}
	if len(report.Monitors) == 0 {
		return nil // nothing was watched, so there's nothing to tell
	}
	return do(ctx, tenancy.MailWeek, nil, report)
}

// Founders sends the people who run Pulse their own numbers.
func Founders(ctx workflow.Context) error {
	var n tenancy.Numbers
	if err := do(ctx, tenancy.CountWeek, &n, scheduled(ctx)); err != nil {
		return err
	}
	return do(ctx, tenancy.MailNumbers, nil, n)
}

// scheduled is when the schedule meant the run to start, which is later than
// now for a run that's caught up after we were down. A run started by hand
// has no schedule, and it's now.
func scheduled(ctx workflow.Context) time.Time {
	key := temporal.NewSearchAttributeKeyTime("TemporalScheduledStartTime")
	if at, ok := workflow.GetTypedSearchAttributes(ctx).GetTime(key); ok {
		return at
	}
	return workflow.Now(ctx)
}

// lastWeek is the Monday at midnight, UTC, of the week before the one t is in.
func lastWeek(t time.Time) time.Time {
	day := t.UTC().Truncate(24 * time.Hour)
	return day.AddDate(0, 0, -(int(day.Weekday())+6)%7-7)
}

var meter = otel.Meter("github.com/dev-marker/pulse/internal/analytics")

// started is when each schedule last started its workflow. A report that
// didn't go out on a Monday shows here as a number that stopped moving.
var started, _ = meter.Float64ObservableGauge(
	"pulse.schedule.started", metric.WithUnit("s"),
	metric.WithDescription("When a schedule last started its workflow, in seconds since 1970"))

// Watch keeps the started gauge up to date for every schedule, from what
// Temporal says about it each time metrics are sent.
func Watch(c client.Client) error {
	_, err := meter.RegisterCallback(
		func(ctx context.Context, o metric.Observer) error {
			for _, s := range schedules {
				d, err := c.ScheduleClient().GetHandle(ctx, s.id).Describe(ctx)
				if err != nil {
					continue
				}
				// Never started yet: it's been waiting since it was made.
				last := d.Info.CreatedAt
				if n := len(d.Info.RecentActions); n > 0 {
					last = d.Info.RecentActions[n-1].ActualTime
				}
				o.ObserveFloat64(started, float64(last.Unix()),
					metric.WithAttributes(attribute.String("schedule", s.id)))
			}
			return nil
		}, started)
	return err
}
