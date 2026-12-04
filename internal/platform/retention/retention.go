// Package retention deletes what a service no longer keeps. Each service has
// one policy in code: for each kind of data, the column that dates it, how
// long it's kept, and why. The same list is what a customer is promised.
package retention

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// A Rule is how long one kind of data is kept.
type Rule struct {
	Table  string        // where it's kept
	Column string        // the time that dates a row
	Keep   time.Duration // how long after that time it's kept
	Why    string        // the reason, the way we'd tell a customer
	Whole  bool          // partitioned by day on Column: old days are dropped whole
}

// A Policy is every rule of one service, and what it keeps on purpose,
// with the reason.
type Policy struct {
	Service string
	Rules   []Rule
	Kept    map[string]string
}

// Day is a day, the unit most periods are said in.
const Day = 24 * time.Hour

// Every service's own plumbing: the record of the events its consumers have
// handled, and its outbox.
var (
	Handled = Rule{Table: "processed_events", Column: "processed_at", Keep: 45 * Day,
		Why: "an event we handled: kept past the 30 days the stream may send it again"}
	Sent = Rule{Table: "outbox", Column: "published_at", Keep: Day,
		Why: "an event that's been sent: a day, to see what the relay did"}
)

// Batch is how many rows one statement deletes, and Pause how long the job
// waits between two of them, so other work gets the table in between.
var (
	Batch = 1000
	Pause = 20 * time.Millisecond
)

// lock is the advisory lock that lets one copy of a service prune at a time.
const lock = "SELECT pg_try_advisory_lock(hashtext('retention'))"

// Prune deletes every row its rule no longer keeps, from every table in the
// policy, a batch at a time with a pause between batches, and says how many
// rows went from each table. Only one copy of a service prunes at a time:
// another copy that asks meanwhile gets false, and does nothing.
func Prune(ctx context.Context, db *pgxpool.Pool, p Policy) (map[string]int64, bool, error) {
	conn, err := db.Acquire(ctx)
	if err != nil {
		return nil, false, err
	}
	defer conn.Release()
	var mine bool
	if err := conn.QueryRow(ctx, lock).Scan(&mine); err != nil || !mine {
		return nil, false, err
	}
	defer conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock(hashtext('retention'))")
	removed := map[string]int64{}
	for _, r := range p.Rules {
		if r.Whole {
			var n int64
			err := conn.QueryRow(ctx, "SELECT rotate_partitions($1, $2)", r.Table, r.Keep).Scan(&n)
			removed[r.Table] += n
			if err != nil {
				return removed, true, fmt.Errorf("retention: %s: %w", r.Table, err)
			}
			continue
		}
		for {
			var n int64
			err := conn.QueryRow(ctx, "SELECT prune($1, $2, $3)", r.Table, r.Keep, Batch).Scan(&n)
			removed[r.Table] += n
			if err != nil {
				return removed, true, fmt.Errorf("retention: %s: %w", r.Table, err)
			}
			if n < int64(Batch) {
				break
			}
			select {
			case <-ctx.Done():
				return removed, true, ctx.Err()
			case <-time.After(Pause):
			}
		}
	}
	return removed, true, nil
}

// Run prunes now, and then every so often, until ctx ends: one line in the
// log for every run, with what it removed.
func Run(db *pgxpool.Pool, p Policy, every time.Duration, log *slog.Logger) func(context.Context) error {
	return func(ctx context.Context) error {
		for {
			start := time.Now()
			removed, mine, err := Prune(ctx, db, p)
			switch {
			case err != nil && ctx.Err() == nil:
				log.WarnContext(ctx, "retention: stopped early", "removed", removed, "err", err)
			case mine:
				took := time.Since(start).Round(time.Millisecond).String()
				log.InfoContext(ctx, "retention: pruned", "removed", removed, "took", took)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(every):
			}
		}
	}
}
