package billing

import (
	"context"
	"errors"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Steps is billing's part of a tenant's life: its subscription, and its
// customer at the payment provider. Each one looks before it changes anything,
// so a step that runs twice does what it did once.
type Steps struct {
	store    *Store
	provider pay.Provider
}

// NewSteps returns billing's steps, for its worker.
func NewSteps(store *Store, provider pay.Provider) *Steps {
	return &Steps{store: store, provider: provider}
}

// Register puts billing's steps on its worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.StartTrial: s.StartTrial, tenancy.OpenAccount: s.OpenAccount,
		tenancy.EndSubscription: s.EndSubscription, tenancy.ResumeSubscription: s.ResumeSubscription,
	})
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
