package monitor

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// ErrShipping is another copy shipping the same shipment right now.
var ErrShipping = errors.New("shipping: another copy is shipping")

// Batch is how many checks one message carries: a few hundred kilobytes,
// well under the megabyte NATS takes in one message.
const Batch = 4000

// settle is how old a check's ID must be before it's shipped. IDs are made
// before their transaction commits, so a newer ID can commit first. A check
// that's still committing must never be passed by the batch after it.
const settle = 5 * time.Second

// A Shipper sends checks to analytics in batches, straight from the table
// they're stored in. The table is the outbox: each shipment keeps its place.
type Shipper struct {
	db  *pgxpool.Pool
	bus *events.Bus
	log *slog.Logger
}

// NewShipper returns a shipper that reads from db and publishes on bus.
func NewShipper(db *pgxpool.Pool, bus *events.Bus, log *slog.Logger) *Shipper {
	return &Shipper{db: db, bus: bus, log: log}
}

// Ship sends the next batch of the shipment called name, and returns how
// many checks it had: none when there's nothing to send.
func (s *Shipper) Ship(ctx context.Context, name string) (int, error) {
	conn, err := s.db.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Release()
	var mine bool
	const lock = "SELECT pg_try_advisory_lock(hashtext('shipping'), hashtext($1))"
	err = conn.QueryRow(ctx, lock, name).Scan(&mine)
	if err != nil || !mine {
		return 0, cmp.Or(err, ErrShipping)
	}
	const unlock = "SELECT pg_advisory_unlock(hashtext('shipping'), hashtext($1))"
	defer conn.Exec(context.WithoutCancel(ctx), unlock, name)

	var after uuid.UUID
	var upto *uuid.UUID
	const next = `UPDATE shipping SET upto = coalesce(upto,
		(SELECT id FROM shippable(after, coalesce(until, uuidv7(-$2::interval)), $3)
			ORDER BY id DESC LIMIT 1))
		WHERE name = $1 RETURNING after, upto`
	if err := conn.QueryRow(ctx, next, name, settle, Batch).Scan(&after, &upto); err != nil {
		return 0, err
	}
	if upto == nil {
		return 0, nil
	}
	checks, err := s.read(ctx, conn, after, *upto)
	if err != nil {
		return 0, err
	}
	payload, err := proto.Marshal(&monitorv1.CheckBatch{Shipment: name, Checks: checks})
	if err != nil {
		return 0, err
	}
	batch := events.Event{
		ID: *upto, Type: events.ChecksRecorded, Tenant: uuid.Nil(), Time: time.Now(), Payload: payload,
	}
	if err := s.bus.Publish(ctx, batch); err != nil {
		return 0, err
	}
	_, err = conn.Exec(ctx, "UPDATE shipping SET after = upto, upto = NULL WHERE name = $1", name)
	return len(checks), err
}

// read is the batch from after up to upto.
func (s *Shipper) read(
	ctx context.Context, conn *pgxpool.Conn, after, upto uuid.UUID,
) ([]*monitorv1.CheckResult, error) {
	rows, _ := conn.Query(ctx, `SELECT id, tenant_id, monitor_id, started_at, up, status_code, error,
		dns_us, connect_us, tls_us, first_byte_us, total_us FROM shippable($1, $2, $3)`, after, upto, Batch)
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*monitorv1.CheckResult, error) {
		var id, tenant, monitor uuid.UUID
		var started time.Time
		c := &monitorv1.CheckResult{}
		err := row.Scan(&id, &tenant, &monitor, &started, &c.Up, &c.StatusCode, &c.Error,
			&c.DnsUs, &c.ConnectUs, &c.TlsUs, &c.FirstByteUs, &c.TotalUs)
		c.Id, c.TenantId, c.MonitorId = id.String(), tenant.String(), monitor.String()
		c.StartedAt = timestamppb.New(started)
		return c, err
	})
}

// Run ships the live checks: the next batch at once while batches are full,
// and a look every second when they aren't.
func (s *Shipper) Run(ctx context.Context) error {
	defer s.report()()
	for {
		n, err := s.Ship(ctx, "live")
		if err != nil && !errors.Is(err, ErrShipping) {
			s.log.WarnContext(ctx, "shipping: will try again", "err", err)
		}
		if n == Batch && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
}

var meter = otel.Meter("github.com/dev-marker/pulse/internal/monitor")

// lag is how old the newest check we've shipped is. Checks come in all the
// time, so while shipping keeps up it's no older than a monitor's interval.
// When shipping stops, it grows by a second every second.
var lag, _ = meter.Float64ObservableGauge(
	"pulse.shipper.lag", metric.WithUnit("s"),
	metric.WithDescription("How old the newest check shipped to analytics is"))

// report keeps the lag gauge up to date, until the stop it returns is called.
func (s *Shipper) report() (stop func()) {
	reg, err := meter.RegisterCallback(
		func(ctx context.Context, o metric.Observer) error {
			// A check's ID is a UUIDv7: the time it was made is in it.
			const age = `SELECT extract(epoch FROM now() - uuid_extract_timestamp(after))::float8
				FROM shipping WHERE name = 'live'`
			var seconds float64
			if err := s.db.QueryRow(ctx, age).Scan(&seconds); err != nil {
				return nil
			}
			o.ObserveFloat64(lag, seconds)
			return nil
		}, lag)
	if err != nil {
		return func() {}
	}
	return func() { _ = reg.Unregister() }
}
