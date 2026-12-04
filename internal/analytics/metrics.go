package analytics

import (
	"context"
	"errors"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// ErrPlatform means somebody who works for a tenant asked for Pulse's own
// numbers. Those belong to no tenant, and no customer may read them.
var ErrPlatform = errors.New("Pulse's own numbers belong to no tenant")

// everyone runs a query over Pulse's own numbers, across every customer. It's
// the one way around the tenant setting that query sends, and it refuses any
// caller with a tenant: a customer's token always has one, and staff's never.
func (s *Store) everyone(ctx context.Context, sql string, args ...any) (driver.Rows, error) {
	if _, ok := tenant.From(ctx); ok {
		return nil, ErrPlatform
	}
	return s.conn.Query(ctx, sql, args...)
}

// A Month is one month's bridge, from the recurring revenue it opened with to
// the one it closed with, in minor units, and what happened to customers.
type Month struct {
	Start                                       time.Time
	Opening, New, Expansion, Contraction, Churn int64
	Reactivation, Standing, Closing             int64
	CustomersStart, CustomersLost, Customers    int32
	TrialsEnded, TrialsConverted                int32
}

// Months is every month from the one that holds from, oldest first.
func (s *Store) Months(ctx context.Context, from time.Time) ([]Month, error) {
	rows, err := s.everyone(ctx, `SELECT month, opening, new, expansion, contraction, churn,
		reactivation, standing, closing, customers_start, customers_lost, customers,
		trials_ended, trials_converted
		FROM mrr_months WHERE month >= toStartOfMonth(?) ORDER BY month`, from)
	if err != nil {
		return nil, err
	}
	var months []Month
	for rows.Next() {
		var m Month
		err := rows.Scan(&m.Start, &m.Opening, &m.New, &m.Expansion, &m.Contraction, &m.Churn,
			&m.Reactivation, &m.Standing, &m.Closing, &m.CustomersStart, &m.CustomersLost,
			&m.Customers, &m.TrialsEnded, &m.TrialsConverted)
		if err != nil {
			return nil, err
		}
		months = append(months, m)
	}
	return months, errors.Join(rows.Err(), rows.Close())
}

// Closing is the recurring revenue at the moment at, worked out without the
// bridge: each customer's latest change before then, added up.
func (s *Store) Closing(ctx context.Context, at time.Time) (int64, error) {
	rows, err := s.everyone(ctx, `SELECT sum(last) FROM (
		SELECT argMax(mrr, (at, event_id)) AS last FROM subscription_changes
		WHERE at < ? GROUP BY tenant_id)`, at)
	if err != nil {
		return 0, err
	}
	var total int64
	for rows.Next() {
		err = rows.Scan(&total)
	}
	return total, errors.Join(err, rows.Err(), rows.Close())
}
