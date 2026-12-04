package events

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var meter = otel.Meter("github.com/dev-marker/pulse/internal/platform/events")

// Two numbers only this package can know. Both are read when metrics are
// sent, not counted as things happen, so they cost nothing in between.
var (
	waiting, _ = meter.Int64ObservableGauge("pulse.events.waiting", metric.WithUnit("{message}"),
		metric.WithDescription("Messages a consumer hasn't finished with yet: how far behind it is"))
	oldest, _ = meter.Float64ObservableGauge("pulse.outbox.oldest", metric.WithUnit("s"),
		metric.WithDescription("How long the oldest event in the outbox has waited to be published"))
)

// report keeps the waiting gauge up to date for the durable consumer called
// name, until the stop it returns is called.
func (b *Bus) report(stream, name string) (stop func()) {
	reg, err := meter.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		cons, err := b.js.Consumer(ctx, stream, name)
		if err != nil {
			return nil // no number is better than a wrong one
		}
		info, err := cons.Info(ctx)
		if err != nil {
			return nil
		}
		behind := int64(info.NumPending) + int64(info.NumAckPending)
		o.ObserveInt64(waiting, behind, metric.WithAttributes(attribute.String("consumer", name)))
		return nil
	}, waiting)
	if err != nil {
		return func() {}
	}
	return func() { _ = reg.Unregister() }
}

// report keeps the oldest gauge up to date for this relay's outbox, until the
// stop it returns is called.
func (r *Relay) report() (stop func()) {
	reg, err := meter.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		const age = `SELECT coalesce(extract(epoch FROM now() - min(created_at)), 0)::float8
			FROM outbox WHERE published_at IS NULL`
		var seconds float64
		if err := r.db.QueryRow(ctx, age).Scan(&seconds); err != nil {
			return nil
		}
		o.ObserveFloat64(oldest, seconds)
		return nil
	}, oldest)
	if err != nil {
		return func() {}
	}
	return func() { _ = reg.Unregister() }
}
