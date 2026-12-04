package events

import (
	"context"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/codes"

	"github.com/dev-marker/pulse/internal/platform/tenant"
)

const (
	ackWait       = 30 * time.Second // silence for this long, and JetStream delivers again
	handleTimeout = 10 * time.Second // what one try of a handler gets
	maxDeliver    = 5                // tries before an event is parked
)

// How long a failed event waits for its second, third, fourth and fifth try.
var retryAfter = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 15 * time.Second}

// A Handler does a service's work for one event. It runs inside a transaction
// of the event's tenant, and what it writes through tx commits together with
// the record that the event was handled. So it happens once, or not at all.
type Handler func(ctx context.Context, tx pgx.Tx, e Event) error

// A Consumer reads one subject for a service, through a durable JetStream
// consumer: JetStream remembers how far it got, across restarts.
type Consumer struct {
	bus     *Bus
	db      *pgxpool.Pool
	name    string
	subject string
	handle  Handler
	log     *slog.Logger
}

// NewConsumer returns a consumer called name, like notify-welcome, that hands
// every event on subject to handle. db needs a processed_events table.
func NewConsumer(
	bus *Bus, db *pgxpool.Pool, name, subject string, handle Handler, log *slog.Logger,
) *Consumer {
	return &Consumer{
		bus: bus, db: db, name: name, subject: subject, handle: handle,
		log: log.With("consumer", name),
	}
}

// Run handles events until ctx is done. When the consumer breaks, because NATS
// is away or somebody deleted it, Run sets it up again.
func (c *Consumer) Run(ctx context.Context) error {
	defer c.bus.report(streamName, c.name)()
	for {
		err := c.consume(ctx)
		if ctx.Err() != nil {
			return nil
		}
		c.log.WarnContext(ctx, "events: consumer stopped, starting again", "err", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

// consume creates the durable consumer, or finds it as an earlier run left it,
// and handles its messages until something breaks.
func (c *Consumer) consume(ctx context.Context) error {
	if err := c.bus.stream(ctx); err != nil {
		return err
	}
	cons, err := c.bus.js.CreateOrUpdateConsumer(ctx, streamName, jetstream.ConsumerConfig{
		Durable:       c.name,
		FilterSubject: c.subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       ackWait,
		MaxDeliver:    maxDeliver,
	})
	if err != nil {
		return err
	}
	// One message at a time. To go faster, run more copies of the service:
	// JetStream shares a durable consumer's messages among them.
	msgs, err := cons.Messages(jetstream.PullMaxMessages(1))
	if err != nil {
		return err
	}
	defer context.AfterFunc(ctx, msgs.Stop)()
	defer msgs.Stop()
	for {
		msg, err := msgs.Next()
		if err != nil {
			return err
		}
		c.deliver(ctx, msg)
	}
}

// deliver handles one message, and tells JetStream how it went.
func (c *Consumer) deliver(ctx context.Context, msg jetstream.Msg) {
	meta, err := msg.Metadata()
	if err != nil {
		return // not a JetStream message: there's nobody to answer
	}
	log := c.log.With("seq", meta.Sequence.Stream, "delivery", meta.NumDelivered)
	e, err := decode(msg.Data())
	if err != nil {
		// Nobody will ever be able to read this one. Trying again can't help.
		log.ErrorContext(ctx, "events: parked, can't be read", "err", err)
		_ = msg.TermWithReason("can't be read")
		return
	}
	log = log.With("event", e.ID, "type", e.Type, "tenant", e.Tenant)
	// Every delivery is a child of the publish, a redelivery too.
	ctx, span := consuming(ctx, msg, c.name+" "+e.Type)
	defer span.End()

	hctx, cancel := context.WithTimeout(ctx, handleTimeout)
	defer cancel()
	switch fresh, err := c.Handle(hctx, e); {
	case err == nil && !fresh:
		log.InfoContext(ctx, "events: seen before, skipped")
		_ = msg.Ack()
	case err == nil:
		log.InfoContext(ctx, "events: handled")
		_ = msg.Ack()
	case meta.NumDelivered >= maxDeliver:
		span.SetStatus(codes.Error, err.Error())
		log.ErrorContext(ctx, "events: parked, out of tries", "err", err)
		_ = msg.TermWithReason("out of tries")
	default:
		span.SetStatus(codes.Error, err.Error())
		wait := retryAfter[min(int(meta.NumDelivered), len(retryAfter))-1]
		log.WarnContext(ctx, "events: failed, will try again", "in", wait.String(), "err", err)
		_ = msg.NakWithDelay(wait)
	}
}

// Handle runs the handler for one event, unless this consumer has handled that
// event before: fresh says which it was. The record and the handler's own
// writes share one transaction, as the event's tenant. That tenant comes from
// the envelope, and from nowhere else.
func (c *Consumer) Handle(ctx context.Context, e Event) (fresh bool, err error) {
	ctx = tenant.With(ctx, e.Tenant)
	if e.Tenant == uuid.Nil() {
		ctx = tenant.Platform(ctx) // Pulse's own event: its rows are nobody else's
	}
	err = tenant.InTx(ctx, c.db, func(tx pgx.Tx) error {
		const record = `INSERT INTO processed_events (consumer, event_id)
			VALUES ($1, $2) ON CONFLICT DO NOTHING`
		tag, err := tx.Exec(ctx, record, c.name, e.ID)
		if err != nil {
			return err
		}
		if fresh = tag.RowsAffected() == 1; !fresh {
			return nil
		}
		return c.handle(ctx, tx, e)
	})
	return fresh && err == nil, err
}
