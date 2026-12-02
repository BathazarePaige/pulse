package monitor

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// outboxKeep is how long a published outbox row stays. That's past the
	// stream's two minute window for spotting duplicates, and long enough to
	// look at what the relay just did.
	outboxKeep = 5 * time.Minute

	// sweepBatch is how many rows one statement deletes, so no lock is held for
	// long, and the relay never waits behind us.
	sweepBatch = 1000
)

// A Sweeper clears out the rows that nobody needs any more. Every prober runs
// one, and the sweep chore makes sure only one of them sweeps at a time.
type Sweeper struct {
	db  *pgxpool.Pool
	log *slog.Logger
}

// NewSweeper returns a sweeper for the database db.
func NewSweeper(db *pgxpool.Pool, log *slog.Logger) *Sweeper {
	return &Sweeper{db: db, log: log}
}

// claim takes the sweep chore if it's due, and moves its due time on: the
// lease. Two copies that ask at once both try, and only one of them gets it.
func (s *Sweeper) claim(ctx context.Context) (bool, error) {
	const claim = "UPDATE chores SET due_at = now() + every WHERE name = 'sweep' AND due_at <= now()"
	tag, err := s.db.Exec(ctx, claim)
	return tag.RowsAffected() == 1, err
}

// Sweep deletes the outbox rows published more than outboxKeep ago, a batch at
// a time, and returns how many it deleted.
func (s *Sweeper) Sweep(ctx context.Context) (int, error) {
	total := 0
	for {
		var n int
		err := s.db.QueryRow(ctx, "SELECT prune_outbox($1, $2)", outboxKeep, sweepBatch).Scan(&n)
		total += n
		if err != nil || n < sweepBatch {
			return total, err
		}
	}
}

// Run sweeps whenever the chore is due and this copy claims it, until ctx is
// done.
func (s *Sweeper) Run(ctx context.Context) error {
	for {
		mine, err := s.claim(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			s.log.WarnContext(ctx, "sweep: can't claim the chore", "err", err)
		case mine:
			n, err := s.Sweep(ctx)
			if err != nil {
				s.log.WarnContext(ctx, "sweep: stopped early", "outbox", n, "err", err)
				break
			}
			s.log.InfoContext(ctx, "sweep: done", "outbox", n)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(10 * time.Second):
		}
	}
}
