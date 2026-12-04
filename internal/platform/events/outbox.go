package events

import (
	"context"
	"log/slog"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/telemetry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
)

// Add writes an event into the service's outbox, inside tx. The event exists
// when that transaction commits, and never if it doesn't.
//
// It takes no tenant. The row gets the tenant of the transaction itself, the
// one that tenant.InTx has set, so an event can't name anybody else's.
func Add(ctx context.Context, tx pgx.Tx, subject string, msg proto.Message) error {
	return add(ctx, tx, nil, subject, msg)
}

// AddFor is Add for work that serves every tenant, like a scheduler. Its
// transaction has no tenant, so the caller names the one the event is for,
// with an ID from a row the database gave it, and never from a request.
func AddFor(ctx context.Context, tx pgx.Tx, org uuid.UUID, subject string, msg proto.Message) error {
	return add(ctx, tx, &org, subject, msg)
}

// AddPlatform is Add for an event about Pulse itself, like a feature flag. It
// belongs to no tenant, so its envelope carries the nil tenant.
func AddPlatform(ctx context.Context, tx pgx.Tx, subject string, msg proto.Message) error {
	return AddFor(ctx, tx, uuid.Nil(), subject, msg)
}

func add(ctx context.Context, tx pgx.Tx, org *uuid.UUID, subject string, msg proto.Message) error {
	payload, err := proto.Marshal(msg)
	if err != nil {
		return err
	}
	// Without a tenant of its own, the event is the transaction's. The trace
	// it's written in goes with it, for the relay to send on.
	const add = `INSERT INTO outbox (tenant_id, type, payload, trace)
		VALUES (coalesce($3, current_setting('app.tenant_id')::uuid), $1, $2, $4)`
	trace := telemetry.Traceparent(ctx)
	if _, err = tx.Exec(ctx, add, subject, payload, org, trace); err != nil {
		return err
	}
	// Wake the relay. Postgres delivers this when the transaction commits, and
	// never if it rolls back.
	_, err = tx.Exec(ctx, "SELECT pg_notify('outbox', '')")
	return err
}

const (
	relayBatch = 100             // rows per transaction
	relayEvery = 5 * time.Second // how often a relay looks, when nobody wakes it
)

// A Relay publishes a service's outbox. It's the only code that publishes
// events, and it never gives up on a row.
//
// Rows leave in the order of their IDs, which is the order they were written.
// That isn't a promise of order: two transactions can commit the other way
// round, and two relays work side by side. A consumer mustn't count on it.
type Relay struct {
	db  *pgxpool.Pool
	bus *Bus
	log *slog.Logger
}

// NewRelay returns a relay for the outbox table in db.
func NewRelay(db *pgxpool.Pool, bus *Bus, log *slog.Logger) *Relay {
	return &Relay{db: db, bus: bus, log: log}
}

// Run publishes rows as they appear, until ctx is done. When NATS or Postgres
// is away it waits, and tries again.
func (r *Relay) Run(ctx context.Context) error {
	defer r.report()()
	wake := make(chan struct{}, 1)
	go r.listen(ctx, wake)
	for {
		n, err := r.Drain(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			r.log.WarnContext(ctx, "outbox: not published yet", "err", err)
		}
		if n == relayBatch {
			continue // there may be more waiting
		}
		select {
		case <-ctx.Done():
			return nil
		case <-wake:
		case <-time.After(relayEvery):
		}
	}
}

// listen keeps one connection that hears about every row Add commits, and
// wakes Run for each. It's a shortcut, and never the only way: a notification
// that gets lost costs one relayEvery, and nothing else.
func (r *Relay) listen(ctx context.Context, wake chan<- struct{}) {
	for {
		err := r.db.AcquireFunc(ctx, func(conn *pgxpool.Conn) error {
			if _, err := conn.Exec(ctx, "LISTEN outbox"); err != nil {
				return err
			}
			for {
				if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
					return err
				}
				select {
				case wake <- struct{}{}:
				default: // Run already knows
				}
			}
		})
		if ctx.Err() != nil {
			return
		}
		r.log.WarnContext(ctx, "outbox: not listening, looking every few seconds instead", "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(relayEvery):
		}
	}
}

// Drain publishes one batch of waiting rows, and returns how many it was.
func (r *Relay) Drain(ctx context.Context) (int, error) {
	var sent []uuid.UUID
	var failed error
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		// SKIP LOCKED: rows that another relay is publishing right now aren't
		// waited for. They're left out, and this relay takes the next ones.
		const waiting = `SELECT id, tenant_id, type, payload, created_at, trace FROM outbox
			WHERE published_at IS NULL ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`
		rows, err := tx.Query(ctx, waiting, relayBatch)
		if err != nil {
			return err
		}
		batch, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (e Event, err error) {
			err = row.Scan(&e.ID, &e.Tenant, &e.Type, &e.Payload, &e.Time, &e.Trace)
			return e, err
		})
		if err != nil {
			return err
		}
		for _, e := range batch {
			// One that fails ends the batch. The ones before it are marked,
			// and the rest wait for the next round.
			if failed = r.bus.publish(ctx, e); failed != nil {
				break
			}
			sent = append(sent, e.ID)
		}
		const mark = `UPDATE outbox SET published_at = now() WHERE id = ANY($1)`
		_, err = tx.Exec(ctx, mark, sent)
		return err
	})
	if err != nil {
		return 0, err
	}
	if len(sent) > 0 {
		r.log.InfoContext(ctx, "outbox: published", "events", len(sent))
	}
	return len(sent), failed
}
