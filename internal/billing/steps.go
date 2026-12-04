package billing

import (
	"context"
	"errors"
	"time"
	"uuid"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/erasure"
	"github.com/dev-marker/pulse/internal/platform/export"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Steps is billing's part of a tenant's life: its subscription, and its
// customer at the payment provider. Each one looks before it changes anything,
// so a step that runs twice does what it did once.
type Steps struct {
	store    *Store
	provider pay.Provider
	files    files.Store
}

// NewSteps returns billing's steps, for its worker. Its part of a copy goes into files.
func NewSteps(store *Store, provider pay.Provider, files files.Store) *Steps {
	return &Steps{store: store, provider: provider, files: files}
}

// Register puts billing's steps on its worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.StartTrial: s.StartTrial, tenancy.OpenAccount: s.OpenAccount,
		tenancy.EndSubscription: s.EndSubscription, tenancy.ResumeSubscription: s.ResumeSubscription,
		tenancy.EraseBilling: s.Erase, tenancy.ExportBilling: s.Export,
	})
}

// erasing is what billing deletes of an organization, and what it keeps.
// Invoices are tax records: the law makes us keep them for years after the
// customer has gone, and that's a reason the erasure rules themselves allow.
// So they stay, with nothing personal in them, and the rows they point at.
var erasing = erasure.Plan{
	Step:   tenancy.EraseBilling,
	Tables: []string{"pending_charges", "customers"},
	Kept: map[string]string{
		"invoices":         "tax records, kept for as long as the law says",
		"invoice_lines":    "the lines of those invoices",
		"usage_statements": "what an invoice's usage line was worked out from",
		"subscriptions":    "the plan and the dates those invoices were for",
		"credits":          "money we owed them, and the invoices it went on",
	},
}

// Erase deletes what billing holds of an organization, except its invoices.
func (s *Steps) Erase(ctx context.Context, org uuid.UUID) (tenancy.Removed, error) {
	return erasure.Delete(ctx, s.store.db, org, erasing)
}

// exporting is what billing puts in an organization's copy: its
// subscriptions, every invoice and every line, and what it was charged.
var exporting = export.Plan{
	Step: tenancy.ExportBilling,
	Tables: []export.Table{
		{Name: "subscriptions", Key: "id"},
		{Name: "pending_charges", Key: "id"},
		{Name: "invoices", Key: "id"},
		{Name: "invoice_lines", Key: "id"},
		{Name: "usage_statements", Key: "id"},
		{Name: "customers", Key: "id"},
		{Name: "credits", Key: "id"},
	},
}

// Export writes billing's part of a copy.
func (s *Steps) Export(ctx context.Context, x tenancy.Export) (tenancy.Part, error) {
	return export.Write(ctx, s.store.db, s.files, x.Dir+"/billing", x.Org, exporting)
}

// StartTrial gives a new organization its trial of Pro.
func (s *Steps) StartTrial(ctx context.Context, org tenancy.Org) (tenancy.Subscription, error) {
	sub, err := s.store.StartTrial(tenant.With(ctx, org.ID), time.Now())
	return contract(sub), err
}

// OpenAccount opens the organization's customer at the payment provider, so a
// card can be added the day they want to pay. The provider may say no, and
// that's final: asking again gets the same answer.
func (s *Steps) OpenAccount(ctx context.Context, org tenancy.Org) error {
	ctx = tenant.With(ctx, org.ID)
	if a, err := s.store.Account(ctx); a.Customer != "" {
		return nil // opened already
	} else if err != nil && !errors.Is(err, ErrNoWayToPay) {
		return err
	}
	customer, err := s.provider.Customer(ctx, org.ID, org.Email)
	if errors.Is(err, pay.ErrRefused) {
		return temporal.NewNonRetryableApplicationError(err.Error(), "refused", err)
	}
	if err != nil {
		return err
	}
	return s.store.Opened(ctx, customer)
}

// EndSubscription ends the organization's subscription now, and returns it as
// it was. It undoes StartTrial, and it's a step of closing.
func (s *Steps) EndSubscription(ctx context.Context, org tenancy.Org) (tenancy.Subscription, error) {
	was, err := s.store.End(tenant.With(ctx, org.ID), time.Now())
	if errors.Is(err, ErrNotFound) {
		return tenancy.Subscription{}, nil // it never had one: nothing to end
	}
	return contract(was), err
}

// ResumeSubscription picks up the subscription that EndSubscription ended.
func (s *Steps) ResumeSubscription(ctx context.Context, org tenancy.Org, was tenancy.Subscription) error {
	if was.Price == "" {
		return nil // it had none to pick up
	}
	ctx = tenant.With(ctx, org.ID)
	price, err := s.store.Price(ctx, was.Price)
	if err != nil {
		return err
	}
	sub := Subscription{ID: was.ID, State: State{Status: Status(was.Status)}, Price: price, End: was.End}
	return s.store.Resume(ctx, sub, time.Now())
}

// contract is a subscription the way the workflows see it.
func contract(sub Subscription) tenancy.Subscription {
	return tenancy.Subscription{
		ID: sub.ID, Plan: sub.Price.PlanID, Price: sub.Price.ID, Status: string(sub.Status), End: sub.End,
	}
}
