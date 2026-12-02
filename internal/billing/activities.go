package billing

import (
	"context"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Activities are everything the subscription workflow does to the world. Each
// one runs as the tenant in its input, and looks at the row before it changes
// it, so running one twice does what running it once does.
type Activities struct {
	store *Store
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

// snapshot is what the workflow needs to know of sub.
func snapshot(org uuid.UUID, sub Subscription) Snapshot {
	return Snapshot{Tenant: org, ID: sub.ID, State: sub.State, Price: sub.Price.ID, End: sub.End}
}
