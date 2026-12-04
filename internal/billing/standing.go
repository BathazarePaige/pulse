package billing

import (
	"context"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Stand announces where every organization's subscription stands right now,
// one event each, for a service that starts keeping their history today:
// its opening balance. Each event is written in that organization's own
// transaction, like every change. It's safe to run twice: a listener keeps
// the first standing of a subscription, and only when it knows nothing else.
func (s *Store) Stand(ctx context.Context) (int, error) {
	const page = 100
	n, after := 0, uuid.Nil()
	for {
		rows, _ := s.db.Query(ctx, "SELECT subscribed($1, $2)", after, page)
		orgs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return n, err
		}
		for _, org := range orgs {
			err := tenant.InTx(tenant.With(ctx, org), s.db, func(tx pgx.Tx) error {
				q := s.q.WithTx(tx)
				row, err := q.GetSubscription(ctx, org)
				if err != nil {
					return err
				}
				sub, err := load(ctx, q, row)
				if err != nil {
					return err
				}
				return events.Add(ctx, tx, events.Standing, announce(row, sub.Price))
			})
			if err != nil {
				return n, err
			}
			n++
		}
		if len(orgs) < page {
			return n, nil
		}
		after = orgs[len(orgs)-1]
	}
}
