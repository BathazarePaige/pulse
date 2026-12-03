// Package metering counts what each organization uses: usage events from every
// service, stored in ClickHouse once each, and added up as they arrive.
package metering

import (
	"context"
	"log/slog"
	"math"
	"time"
	"uuid"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/usage"
)

// Store keeps usage in ClickHouse.
type Store struct {
	conn driver.Conn
	log  *slog.Logger
}

// NewStore returns a store that works through conn.
func NewStore(conn driver.Conn, log *slog.Logger) *Store {
	return &Store{conn: conn, log: log}
}

// A fact is one usage event, read and checked, as the row it becomes.
type fact struct {
	tenant   uuid.UUID
	meter    string
	at       time.Time
	id       uuid.UUID
	quantity uint32
}

// Record stores a batch of usage events, each one once. It's the batcher's
// flush: when it returns nil, every event in the batch is in the table.
func (s *Store) Record(ctx context.Context, batch []events.Event) error {
	facts := s.read(ctx, batch)
	if len(facts) == 0 {
		return nil
	}
	seen, err := s.seen(ctx, facts)
	if err != nil {
		return err
	}
	// We send our own batches, so the server needn't wait to gather more.
	ctx = ch.Context(ctx, ch.WithSettings(ch.Settings{"async_insert": 0}))
	insert, err := s.conn.PrepareBatch(ctx, "INSERT INTO usage_events (tenant_id, meter, at, id, quantity)")
	if err != nil {
		return err
	}
	defer insert.Close()
	skipped := 0
	for _, f := range facts {
		if seen[f.id] {
			skipped++
			continue
		}
		seen[f.id] = true // a second copy in this same batch is seen too
		if err := insert.Append(f.tenant.String(), f.meter, f.at, f.id.String(), f.quantity); err != nil {
			return err
		}
	}
	if skipped > 0 {
		s.log.InfoContext(ctx, "usage: seen before, skipped", "events", skipped)
	}
	return insert.Send()
}

// read turns events into facts. An event we can't count is logged and left
// out: one bad event mustn't hold up everybody's usage.
func (s *Store) read(ctx context.Context, batch []events.Event) []fact {
	facts := make([]fact, 0, len(batch))
	for _, e := range batch {
		var u meteringv1.Usage
		err := e.Decode(&u)
		if err != nil || !usage.Known(u.GetMeter()) || u.GetQuantity() < 1 ||
			u.GetQuantity() > math.MaxUint32 {
			s.log.ErrorContext(ctx, "usage: can't count this one", "event", e.ID, "type", e.Type,
				"meter", u.GetMeter(), "quantity", u.GetQuantity(), "err", err)
			continue
		}
		facts = append(facts, fact{
			tenant: e.Tenant, meter: u.GetMeter(), at: e.Time.UTC().Truncate(time.Second),
			id: e.ID, quantity: uint32(u.GetQuantity()),
		})
	}
	return facts
}

// seen returns the facts of the batch that are in the table already. It asks
// by the sorting key, so it reads a few granules, not the table.
func (s *Store) seen(ctx context.Context, facts []fact) (map[uuid.UUID]bool, error) {
	tenants, ids := make([]string, 0, len(facts)), make([]string, 0, len(facts))
	first, last := facts[0].at, facts[0].at
	for _, f := range facts {
		tenants, ids = append(tenants, f.tenant.String()), append(ids, f.id.String())
		if f.at.Before(first) {
			first = f.at
		}
		if f.at.After(last) {
			last = f.at
		}
	}
	const query = `SELECT id FROM usage_events
		WHERE tenant_id IN (?) AND at BETWEEN ? AND ? AND id IN (?)`
	rows, err := s.conn.Query(ctx, query, tenants, first, last, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[uuid.UUID]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		seen[uuid.MustParse(id)] = true
	}
	return seen, rows.Err()
}

// Counted is how much of meter org used from from until to, from every event
// stored: what a bill is made from.
func (s *Store) Counted(
	ctx context.Context, org uuid.UUID, meter string, from, to time.Time,
) (int64, error) {
	const count = `SELECT sum(quantity) FROM usage_events
		WHERE tenant_id = ? AND meter = ? AND at >= ? AND at < ?`
	var n uint64
	from, to = from.Truncate(time.Second), to.Truncate(time.Second)
	err := s.conn.QueryRow(ctx, count, org.String(), meter, from, to).Scan(&n)
	return int64(n), err
}
