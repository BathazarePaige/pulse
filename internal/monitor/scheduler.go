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
	// claimEvery is how often a scheduler looks.
	claimEvery = 250 * time.Millisecond

	// queueAhead is how many jobs may wait in the queue for a prober. Three
	// probers take about twenty jobs between two looks, so a hundred keeps
	// every slot busy. And no job ever waits behind more than a hundred.
	queueAhead = 100

	// inFlight is how many turns a tenant may have out at once, claimed and with
	// no result yet, until entitlements tells us the number its plan allows. It's
	// less than one prober's slots, so one tenant's slow sites can't take them all.
	inFlight = 24
)

// A Queue is where the jobs wait. It says how many no worker has taken yet.
type Queue interface {
	Waiting(ctx context.Context) (int, error)
}

// A Scheduler turns monitors that are due into check jobs. Run as many as you
// like, one in every prober: they share the work, and two of them never claim
// the same turn.
type Scheduler struct {
	db    *pgxpool.Pool
	queue Queue
	log   *slog.Logger
}

// NewScheduler returns a scheduler for the schedule in db. It never lets queue
// grow past queueAhead.
func NewScheduler(db *pgxpool.Pool, queue Queue, log *slog.Logger) *Scheduler {
	return &Scheduler{db: db, queue: queue, log: log}
}

// Claim takes up to limit due monitors, moves each one on to its next turn, and
// adds a check job for this turn to the outbox, all in one transaction. So a
// claimed turn has its job, and a turn without one was never claimed.
func (s *Scheduler) Claim(ctx context.Context, limit int) (int, error) {
	var n int
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		due, err := db.New(tx).ClaimDue(ctx, db.ClaimDueParams{InFlight: inFlight, Max: int32(limit)})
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
		_, err := s.next(ctx)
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
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(claimEvery):
		}
	}
}

// next claims as many turns as the queue has room for. When it's full, the
// turns that are due wait in the schedule, where we still decide what goes next.
func (s *Scheduler) next(ctx context.Context) (int, error) {
	waiting, err := s.queue.Waiting(ctx)
	if err != nil {
		return 0, err
	}
	room := queueAhead - waiting
	if room <= 0 {
		return 0, nil
	}
	return s.Claim(ctx, room)
}
