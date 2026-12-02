package monitor

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/internal/monitor/db"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Allowance is the handler for the entitlements service's news about an
// organization. The scheduler claims for every tenant at once, with nobody's
// token, so it can't ask: it reads this copy, from the database.
func (s *Store) Allowance(ctx context.Context, tx pgx.Tx, e events.Event) error {
	var set entitlementsv1.Entitlements
	if err := e.Decode(&set); err != nil {
		return err
	}
	n, ok := set.GetLimits()[entitled.ChecksInFlight]
	if !ok {
		return fmt.Errorf("%w: %s isn't in the set", entitled.ErrUnknown, entitled.ChecksInFlight)
	}
	return s.q.WithTx(tx).SetAllowance(ctx, db.SetAllowanceParams{
		TenantID: e.Tenant, ChecksInFlight: int32(n), ChangedAt: e.Time,
	})
}
