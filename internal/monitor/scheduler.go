package monitor

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/monitor/db"
	"github.com/dev-marker/pulse/internal/platform/events"
)

const (
	claimBatch = 500         // monitors per claim
	claimEvery = time.Second // how often a scheduler looks, when the last claim wasn't full
)

// A Scheduler turns monitors that are due into check jobs. Run as many as you
// like, one in every prober: they share the work, and two of them never claim
// the same turn.
type Scheduler struct {
	db  *pgxpool.Pool
	log *slog.Logger
}

// NewScheduler returns a scheduler for the schedule in db.
func NewScheduler(db *pgxpool.Pool, log *slog.Logger) *Scheduler {
	return &Scheduler{db: db, log: log}
}

// Claim takes up to limit due monitors, moves each one on to its next turn, and
// adds a check job for this turn to the outbox, all in one transaction. So a
// claimed turn has its job, and a turn without one was never claimed.
func (s *Scheduler) Claim(ctx context.Context, limit int) (int, error) {
	var n int
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		due, err := db.New(tx).ClaimDue(ctx, int32(limit))
		if err != nil {
			return err
		}
		for _, d := range due {
			job := &monitorv1.CheckJob{MonitorId: d.MonitorID.String(), DueAt: timestamppb.New(d.DueAt)}
			if err := events.AddFor(ctx, tx, d.TenantID, events.CheckJob, job); err != nil {
				return err
			}
		}
		n = len(due)
		return nil
	})
	return n, err
}

// Run claims due monitors until ctx is done. When Postgres is away, it waits
// and tries again.
func (s *Scheduler) Run(ctx context.Context) error {
	failing := false
	for {
		n, err := s.Claim(ctx, claimBatch)
		if ctx.Err() != nil {
			return nil
		}
		// One line when claiming stops working, and one when it works again.
		switch {
		case err != nil && !failing:
			s.log.WarnContext(ctx, "scheduler: can't claim, will keep trying", "err", err)
		case err == nil && failing:
			s.log.InfoContext(ctx, "scheduler: claiming again")
		}
		failing = err != nil
		if n == claimBatch {
			continue // there may be more
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(claimEvery):
		}
	}
}
