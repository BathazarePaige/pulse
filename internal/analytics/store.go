// Package analytics answers what an organization's checks add up to: uptime,
// how many, and how fast, over any range. Monitor ships every check here in
// batches, and ClickHouse keeps them, with rollups made as they arrive.
package analytics

import (
	"context"
	"log/slog"
	"uuid"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Store keeps checks in ClickHouse.
type Store struct {
	conn driver.Conn
	log  *slog.Logger
}

// NewStore returns a store that works through conn.
func NewStore(conn driver.Conn, log *slog.Logger) *Store {
	return &Store{conn: conn, log: log}
}

// Record stores batches of checks, each batch once. It's the batcher's flush:
// when it returns nil, every batch is in the table, and in the rollups.
func (s *Store) Record(ctx context.Context, batches []events.Event) error {
	for _, e := range batches {
		var batch monitorv1.CheckBatch
		if err := e.Decode(&batch); err != nil {
			s.log.ErrorContext(ctx, "checks: can't read this batch", "batch", e.ID, "err", err)
			continue
		}
		if err := s.insert(ctx, e.ID, batch.GetChecks()); err != nil {
			return err
		}
		s.log.InfoContext(ctx, "checks: batch stored", "batch", e.ID, "shipment", batch.GetShipment(),
			"checks", len(batch.GetChecks()))
	}
	return nil
}

// insert writes one batch as one insert, with the batch's ID as its token. A
// batch that comes again has the same ID, and ClickHouse drops it: from the
// table, and from every rollup, because each one remembers tokens too.
func (s *Store) insert(ctx context.Context, batch uuid.UUID, checks []*monitorv1.CheckResult) error {
	ctx = ch.Context(ctx, ch.WithSettings(ch.Settings{
		"insert_deduplicate":         1,
		"insert_deduplication_token": batch.String(),
		"async_insert":               0,
	}))
	insert, err := s.conn.PrepareBatch(ctx, `INSERT INTO check_results (tenant_id, monitor_id,
		started_at, id, up, status_code, error, dns_us, connect_us, tls_us, first_byte_us, total_us)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, c := range checks {
		err := insert.Append(c.GetTenantId(), c.GetMonitorId(), c.GetStartedAt().AsTime(), c.GetId(),
			c.GetUp(), uint16(c.GetStatusCode()), c.GetError(), uint32(c.GetDnsUs()),
			uint32(c.GetConnectUs()), uint32(c.GetTlsUs()), uint32(c.GetFirstByteUs()),
			uint32(c.GetTotalUs()))
		if err != nil {
			return err
		}
	}
	return insert.Send()
}

// scoped is ctx with its organization in the setting the row policy reads.
// Without an organization, nothing is read.
func scoped(ctx context.Context) (context.Context, error) {
	org, ok := tenant.From(ctx)
	if !ok {
		return nil, tenant.ErrNoTenant
	}
	setting := ch.Settings{"SQL_tenant_id": ch.CustomSetting{Value: org.String()}}
	return ch.Context(ctx, ch.WithSettings(setting)), nil
}

// query runs sql for the calling organization only: ClickHouse's row policy
// reads the setting it sends, and a query without it fails.
func (s *Store) query(ctx context.Context, sql string, args ...any) (driver.Rows, error) {
	ctx, err := scoped(ctx)
	if err != nil {
		return nil, err
	}
	return s.conn.Query(ctx, sql, args...)
}

// exec is query, for a statement that returns no rows.
func (s *Store) exec(ctx context.Context, sql string, args ...any) error {
	ctx, err := scoped(ctx)
	if err != nil {
		return err
	}
	return s.conn.Exec(ctx, sql, args...)
}
