package billing

import (
	"context"
	"errors"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/files"
)

// Workflows tells each subscription's workflow what happened to it, from
// billing's own events.
type Workflows struct {
	client client.Client
}

// NewWorkflows returns Workflows that reach Temporal through c.
func NewWorkflows(c client.Client) *Workflows {
	return &Workflows{client: c}
}

// Tell is the handler for every event about a subscription. The event says
// what the subscription is like now, and its workflow hears that as a signal.
// The first event starts the workflow, with the signal in its history. A
// subscription that's canceled is news too: its workflow stops waiting for it.
func (w *Workflows) Tell(ctx context.Context, _ pgx.Tx, e events.Event) error {
	var msg billingv1.SubscriptionChanged
	if err := e.Decode(&msg); err != nil {
		return err
	}
	id, err := uuid.Parse(msg.GetSubscriptionId())
	if err != nil {
		return err
	}
	sub := Snapshot{
		Tenant: e.Tenant, ID: id, Price: msg.GetPriceId(), End: msg.GetCurrentPeriodEnd().AsTime(),
		State: State{Status: Status(msg.GetStatus()), CancelAtEnd: msg.GetCancelAtPeriodEnd()},
	}
	_, err = w.client.SignalWithStartWorkflow(ctx, WorkflowID(sub), SignalChanged, sub,
		client.StartWorkflowOptions{
			ID:        WorkflowID(sub),
			TaskQueue: TaskQueue,
			// One story per subscription. Once it's over, nothing starts it again.
			WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		}, Lifecycle, sub)
	var over *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &over) {
		return nil // the story is over: there's nobody left to tell
	}
	return err
}

// Paid is the handler for the news of an invoice's payment. The subscription's
// workflow hears it as a signal.
func (w *Workflows) Paid(ctx context.Context, _ pgx.Tx, e events.Event) error {
	var msg billingv1.InvoicePayment
	if err := e.Decode(&msg); err != nil {
		return err
	}
	sub, err := uuid.Parse(msg.GetSubscriptionId())
	if err != nil {
		return err
	}
	inv, err := uuid.Parse(msg.GetInvoiceId())
	if err != nil {
		return err
	}
	news := Outcome{Invoice: inv, Paid: e.Type == events.InvoicePaid, Reason: msg.GetReason()}
	return w.signal(ctx, Snapshot{Tenant: e.Tenant, ID: sub}, SignalPayment, news)
}

// Attached is the handler for a new way to pay, while a subscription is past
// due. Its workflow hears it as a signal, and tries it at once.
func (w *Workflows) Attached(ctx context.Context, _ pgx.Tx, e events.Event) error {
	var msg billingv1.PaymentMethodAttached
	if err := e.Decode(&msg); err != nil {
		return err
	}
	sub, err := uuid.Parse(msg.GetSubscriptionId())
	if err != nil {
		return err
	}
	return w.signal(ctx, Snapshot{Tenant: e.Tenant, ID: sub}, SignalMethod, nil)
}

// Usage returns the handler for metering's statements. A statement becomes a
// charge, and the subscription's workflow hears that the period is counted.
// The signal goes before the commit: if the commit fails, the statement comes
// again, and its charge waits for the next invoice.
func (w *Workflows) Usage(store *Store) events.Handler {
	return func(ctx context.Context, tx pgx.Tx, e events.Event) error {
		sub, end, err := store.Stated(ctx, tx, e)
		if err != nil {
			return err
		}
		return w.signal(ctx, Snapshot{Tenant: e.Tenant, ID: sub.ID}, SignalUsage, end)
	}
}

// signal sends a running workflow a signal, and arg with it.
func (w *Workflows) signal(ctx context.Context, sub Snapshot, name string, arg any) error {
	err := w.client.SignalWorkflow(ctx, WorkflowID(sub), "", name, arg)
	var gone *serviceerror.NotFound
	if errors.As(err, &gone) {
		return nil // the story is over: there's nobody left to tell
	}
	return err
}

// RunWorker returns billing's worker, for server.Go. It runs the subscription
// workflows and their activities from the billing task queue, until ctx ends.
func RunWorker(
	c client.Client, store *Store, provider pay.Provider, schedule Schedule, files files.Store,
) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		w := worker.New(c, TaskQueue, worker.Options{})
		w.RegisterWorkflow(Lifecycle)
		w.RegisterActivity(&Activities{store: store, provider: provider, schedule: schedule})
		// And billing's steps of every tenant's onboarding and offboarding.
		NewSteps(store, provider, files).Register(w)
		if err := w.Start(); err != nil {
			return err
		}
		<-ctx.Done()
		w.Stop()
		return nil
	}
}
