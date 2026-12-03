package metering

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"google.golang.org/protobuf/types/known/timestamppb"

	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// query runs sql for the organization in ctx, and for nobody else. Our tables'
// row policy reads the tenant from the setting SQL_tenant_id, and scoped is
// the only place that sets it. Without a tenant, nothing runs at all.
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

// scoped is ctx with its organization in the setting the row policy reads.
func scoped(ctx context.Context) (context.Context, error) {
	org, ok := tenant.From(ctx)
	if !ok {
		return nil, tenant.ErrNoTenant
	}
	setting := ch.Settings{"SQL_tenant_id": ch.CustomSetting{Value: org.String()}}
	return ch.Context(ctx, ch.WithSettings(setting)), nil
}

// ErrGrain is a grain we don't add up by.
var ErrGrain = errors.New("grain must be hour, day or month")

// grains is where each grain's points start: an hour, its midnight, or the
// first of its month. It's a fixed list, never text from a request.
var grains = map[meteringv1.Grain]string{
	meteringv1.Grain_GRAIN_HOUR:  "hour",
	meteringv1.Grain_GRAIN_DAY:   "toStartOfDay(hour)",
	meteringv1.Grain_GRAIN_MONTH: "toDateTime(toStartOfMonth(hour), 'UTC')",
}

// Usage returns what the organization in ctx used from from until to: for
// each meter, the total, and a point for every hour, day or month with any.
func (s *Store) Usage(
	ctx context.Context, from, to time.Time, grain meteringv1.Grain,
) ([]*meteringv1.Meter, error) {
	start, ok := grains[grain]
	if !ok {
		return nil, ErrGrain
	}
	rows, err := s.query(ctx, `SELECT meter, `+start+` AS start, sum(quantity)
		FROM usage_hourly
		WHERE hour >= ? AND hour < ?
		GROUP BY meter, start
		ORDER BY meter, start`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var meters []*meteringv1.Meter
	for rows.Next() {
		var meter string
		var at time.Time
		var quantity uint64
		if err := rows.Scan(&meter, &at, &quantity); err != nil {
			return nil, err
		}
		if len(meters) == 0 || meters[len(meters)-1].GetMeter() != meter {
			meters = append(meters, &meteringv1.Meter{Meter: meter})
		}
		m := meters[len(meters)-1]
		m.Total += int64(quantity)
		m.Points = append(m.Points, &meteringv1.Point{Start: timestamppb.New(at), Quantity: int64(quantity)})
	}
	return meters, rows.Err()
}

// Hourly emits the organization's usage, one meter and one hour to a line,
// oldest first, for its copy. The row policy keeps it to that organization.
func (s *Store) Hourly(ctx context.Context, emit func([]byte) error) error {
	rows, err := s.query(ctx, `SELECT meter, hour, sum(quantity) FROM usage_hourly
		GROUP BY meter, hour ORDER BY hour, meter`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var line struct {
			Meter    string    `json:"meter"`
			Hour     time.Time `json:"hour"`
			Quantity uint64    `json:"quantity"`
		}
		if err := rows.Scan(&line.Meter, &line.Hour, &line.Quantity); err != nil {
			return err
		}
		b, err := json.Marshal(line)
		if err != nil {
			return err
		}
		if err := emit(b); err != nil {
			return err
		}
	}
	return rows.Err()
}
