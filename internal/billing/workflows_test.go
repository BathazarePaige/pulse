package billing

import (
	"context"
	"testing"
	"time"
	"uuid"

	"go.temporal.io/api/enums/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/platform/durable/durabletest"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// announced counts the events of one kind an organization has in the outbox.
func announced(t *testing.T, s *Store, ctx context.Context, subject string) int {
	t.Helper()
	org, _ := tenant.From(ctx)
	var n int
	const count = "SELECT count(*) FROM outbox WHERE tenant_id = $1 AND type = $2"
	if err := s.db.QueryRow(ctx, count, org, subject).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A worker can die after an activity's commit and before it reports, and the
// activity runs again. The second run must change nothing.
func TestActivitiesRunTwice(t *testing.T) {
	s := newStore(t)
	a := &Activities{store: s}
	acme, e := signUp(t, s)
	globex, f := signUp(t, s)
	for _, e := range []events.Event{e, f} {
		if _, err := trials(s).Handle(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	// Acme's trial ends, twice over: one cancel, and one event that says so.
	trial, err := s.Subscription(acme)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		in := snapshot(e.Tenant, trial)
		if _, err := a.EndTrial(t.Context(), in, trial.End); err != nil {
			t.Fatal(err)
		}
	}
	if n := announced(t, s, acme, events.SubscriptionCanceled); n != 1 {
		t.Fatalf("%d cancels announced, want one", n)
	}
	// Globex pays, and its first period ends, twice over: one renewal.
	paid, err := s.Apply(globex, TrialConverted, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := a.Renew(t.Context(), snapshot(f.Tenant, paid), paid.End); err != nil {
			t.Fatal(err)
		}
	}
	if got := owed(t, s, globex); len(got) != 2 {
		t.Fatalf("owes %v, want the first period and one renewal", got)
	}
}

// The first event about a subscription starts its workflow, and the next one
// is a signal to it. Once the story is over, no event starts it again.
func TestOneStoryPerSubscription(t *testing.T) {
	c := durabletest.Dial(t)
	w := NewWorkflows(c)
	sub := Snapshot{
		Tenant: uuid.NewV7(), ID: uuid.NewV7(), State: State{Status: Trialing},
		End: time.Now().Add(14 * 24 * time.Hour),
	}
	payload, err := proto.Marshal(&billingv1.SubscriptionChanged{
		SubscriptionId: sub.ID.String(), Status: string(Trialing),
		CurrentPeriodEnd: timestamppb.New(sub.End),
	})
	if err != nil {
		t.Fatal(err)
	}
	e := events.Event{
		ID: uuid.NewV7(), Type: events.SubscriptionCreated, Tenant: sub.Tenant, Payload: payload,
	}
	id := WorkflowID(sub)
	t.Cleanup(func() { _ = c.TerminateWorkflow(context.Background(), id, "", "the test is over") })

	tell := func() string {
		t.Helper()
		if err := w.Tell(t.Context(), nil, e); err != nil {
			t.Fatal(err)
		}
		d, err := c.DescribeWorkflowExecution(t.Context(), id, "")
		if err != nil {
			t.Fatal(err)
		}
		return d.GetWorkflowExecutionInfo().GetExecution().GetRunId()
	}
	first := tell()
	e.Type = events.SubscriptionChanged
	if again := tell(); again != first {
		t.Fatalf("a second event started run %s, want it to signal run %s", again, first)
	}
	if err := c.TerminateWorkflow(t.Context(), id, "", "its story is over"); err != nil {
		t.Fatal(err)
	}
	d, err := c.DescribeWorkflowExecution(t.Context(), id, "")
	if err != nil {
		t.Fatal(err)
	}
	after, status := tell(), d.GetWorkflowExecutionInfo().GetStatus()
	if after != first || status != enums.WORKFLOW_EXECUTION_STATUS_TERMINATED {
		t.Fatalf("after the end, an event started run %s", after)
	}
}
