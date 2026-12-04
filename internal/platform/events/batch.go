package events

import (
	"context"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/trace"
)

// A Flush stores one batch of events for good, or returns an error. The
// batcher acks the events only after it returns nil.
type Flush func(ctx context.Context, batch []Event) error

// A Batcher reads one subject through a durable consumer, like a Consumer,
// and hands its events on in batches: as many as arrive in wait, and at most
// size. It's for a store that wants a few big writes, not many small ones.
type Batcher struct {
	bus     *Bus
	name    string
	subject string
	size    int
	wait    time.Duration
	flush   Flush
	log     *slog.Logger
}

// NewBatcher returns a batcher called name, like metering-usage, that hands
// the events on subject to flush, size at a time or every wait.
func NewBatcher(
	bus *Bus, name, subject string, size int, wait time.Duration, flush Flush, log *slog.Logger,
) *Batcher {
	return &Batcher{
		bus: bus, name: name, subject: subject, size: size, wait: wait, flush: flush,
		log: log.With("consumer", name),
	}
}

// Run hands on batches until ctx is done. When the consumer breaks, Run sets
// it up again.
func (b *Batcher) Run(ctx context.Context) error {
	defer b.bus.report(streamName, b.name)()
	for {
		err := b.consume(ctx)
		if ctx.Err() != nil {
			return nil
		}
		b.log.WarnContext(ctx, "events: batcher stopped, starting again", "err", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

// Waiting is how many events wait for this batcher: how far behind it is.
func (b *Batcher) Waiting(ctx context.Context) (int, error) {
	cons, err := b.bus.js.Consumer(ctx, streamName, b.name)
	if err != nil {
		return 0, err
	}
	info, err := cons.Info(ctx)
	if err != nil {
		return 0, err
	}
	return int(info.NumPending), nil
}

// consume asks for a batch, hands it on, and asks for the next one.
func (b *Batcher) consume(ctx context.Context) error {
	if err := b.bus.stream(ctx); err != nil {
		return err
	}
	cons, err := b.bus.js.CreateOrUpdateConsumer(ctx, streamName, jetstream.ConsumerConfig{
		Durable:       b.name,
		FilterSubject: b.subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       ackWait,
	})
	if err != nil {
		return err
	}
	for ctx.Err() == nil {
		// Up to size events, or whatever came in wait, whichever is first.
		fetched, err := cons.Fetch(b.size, jetstream.FetchMaxWait(b.wait))
		if err != nil {
			return err
		}
		var msgs []jetstream.Msg
		for msg := range fetched.Messages() {
			msgs = append(msgs, msg)
		}
		if err := fetched.Error(); err != nil && len(msgs) == 0 {
			return err
		}
		if len(msgs) > 0 {
			b.deliver(ctx, msgs)
		}
	}
	return nil
}

// deliver hands one batch to flush, and tells JetStream how it went.
func (b *Batcher) deliver(ctx context.Context, msgs []jetstream.Msg) {
	batch := make([]Event, 0, len(msgs))
	kept := msgs[:0]
	for _, msg := range msgs {
		e, err := decode(msg.Data())
		if err != nil {
			b.log.ErrorContext(ctx, "events: parked, can't be read", "err", err)
			_ = msg.TermWithReason("can't be read")
			continue
		}
		batch = append(batch, e)
		kept = append(kept, msg)
	}
	// A batch has many causes, so it starts a trace of its own, linked to each.
	if links := linksOf(kept); len(links) > 0 {
		var span trace.Span
		ctx, span = tracer.Start(ctx, b.name+" batch", trace.WithNewRoot(), trace.WithLinks(links...))
		defer span.End()
	}
	// A batch that has started finishes, even when the service is stopping.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), handleTimeout)
	defer cancel()
	if err := b.flush(fctx, batch); err != nil {
		b.log.WarnContext(ctx, "events: batch failed, will try again", "events", len(batch), "err", err)
		for _, msg := range kept {
			_ = msg.NakWithDelay(again(msg))
		}
		return
	}
	lost := 0
	for _, msg := range kept {
		if err := msg.Ack(); err != nil {
			lost++
		}
	}
	if lost > 0 {
		// Stored, and NATS never heard: these come again after the ack wait.
		b.log.WarnContext(ctx, "events: batch stored, acks lost", "events", len(batch), "lost", lost)
		return
	}
	b.log.DebugContext(ctx, "events: batch stored", "events", len(batch))
}

// again is how long a message waits before it's delivered again: longer each
// time, up to the longest wait we have.
func again(msg jetstream.Msg) time.Duration {
	n := 1
	if meta, err := msg.Metadata(); err == nil {
		n = int(meta.NumDelivered)
	}
	return retryAfter[min(n, len(retryAfter))-1]
}
