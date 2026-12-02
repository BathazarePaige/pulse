package identity

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Standing is the handler for billing's word on an organization: suspended, or
// restored. The organization is the tenant in the envelope.
func (s *PostgresStore) Standing(ctx context.Context, tx pgx.Tx, e events.Event) error {
	return s.q.WithTx(tx).SetStanding(ctx, db.SetStandingParams{
		OrganizationID: e.Tenant, Suspended: e.Type == events.AccountSuspended, ChangedAt: e.Time,
	})
}
