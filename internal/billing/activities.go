package billing

import (
	"context"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Activities are everything the subscription workflow does to the world. Each
// one runs as the tenant in its input, and looks at the row before it changes
// it, so running one twice does what running it once does.
type Activities struct {
	store    *Store
	provider pay.Provider
}

// EndTrial ends the trial, if it's still on and over at the moment at.
func (a *Activities) EndTrial(ctx context.Context, s Snapshot, at time.Time) (Snapshot, error) {
	sub, err := a.store.EndTrial(tenant.With(ctx, s.Tenant), at)
	return snapshot(s.Tenant, sub), err
}

// Renew ends the period, if it's over at the moment at, and starts the next.
func (a *Activities) Renew(ctx context.Context, s Snapshot, at time.Time) (Snapshot, error) {
	sub, err := a.store.Renew(tenant.With(ctx, s.Tenant), at)
	return snapshot(s.Tenant, sub), err
}

// RemindTrial says, once, that the trial ends soon.
func (a *Activities) RemindTrial(ctx context.Context, s Snapshot, at time.Time) (Snapshot, error) {
	sub, err := a.store.RemindTrial(tenant.With(ctx, s.Tenant), at)
	return snapshot(s.Tenant, sub), err
}

// Invoice bills the period that has just started.
func (a *Activities) Invoice(ctx context.Context, s Snapshot) (Invoice, error) {
	return a.store.Invoice(tenant.With(ctx, s.Tenant))
}

// Charge asks the provider for an invoice's total. The invoice's ID is the
// key, so a try that runs again gets the first answer, and charges nothing new.
func (a *Activities) Charge(ctx context.Context, s Snapshot, inv Invoice) (pay.Payment, error) {
	account, err := a.store.Account(tenant.With(ctx, s.Tenant))
	if err != nil {
		return pay.Payment{}, err
	}
	return a.provider.Charge(ctx, pay.Charge{
		Customer: account.Customer, Method: account.Method, Amount: inv.Total,
		Key: inv.ID.String(), Tenant: s.Tenant, Invoice: inv.ID,
	})
}

// Settle moves the subscription on, with how its invoice went.
func (a *Activities) Settle(ctx context.Context, s Snapshot, invoice uuid.UUID) (Snapshot, error) {
	sub, err := a.store.Settle(tenant.With(ctx, s.Tenant), invoice)
	return snapshot(s.Tenant, sub), err
}

// snapshot is what the workflow needs to know of sub.
func snapshot(org uuid.UUID, sub Subscription) Snapshot {
	return Snapshot{Tenant: org, ID: sub.ID, State: sub.State, Price: sub.Price.ID, End: sub.End}
}
