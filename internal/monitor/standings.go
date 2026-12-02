package monitor

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/monitor/db"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Standing is the handler for billing's word on an organization. A suspended
// organization's monitors come off the schedule, and a restored one's go back
// on, with their settings: nothing about them was deleted.
func (s *Store) Standing(ctx context.Context, tx pgx.Tx, e events.Event) error {
	q := s.q.WithTx(tx)
	suspended := e.Type == events.AccountSuspended
	n, err := q.SetStanding(ctx, db.SetStandingParams{
		TenantID: e.Tenant, Suspended: suspended, ChangedAt: e.Time,
	})
	if err != nil || n == 0 {
		return err // or older news than what we know
	}
	if suspended {
		return q.UnscheduleAll(ctx, e.Tenant)
	}
	return q.ScheduleAll(ctx, e.Tenant)
}
