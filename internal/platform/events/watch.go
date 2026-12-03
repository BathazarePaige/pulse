package events

import (
	"context"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// Watch calls hear with every event on subject from now on, until ctx is done.
// A Consumer shares its events among the copies of a service, so each event
// is handled once. Here every copy hears every event: each one has a consumer
// of its own, made new at every start, with no name, no acks and no memory.
func (b *Bus) Watch(ctx context.Context, subject string, hear func(Event)) error {
	return b.WatchSince(ctx, subject, time.Time{}, hear)
}

// WatchSince is Watch, starting with the events stored since a moment, or from
// now on for the zero time. After a break, it hears them again from there.
func (b *Bus) WatchSince(ctx context.Context, subject string, since time.Time, hear func(Event)) error {
	for {
		_ = b.watch(ctx, subject, since, hear)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

// watch hears events through an ordered consumer: JetStream sends them in
// order, and the client makes the consumer again when a message goes missing.
func (b *Bus) watch(ctx context.Context, subject string, since time.Time, hear func(Event)) error {
	if err := b.stream(ctx); err != nil {
		return err
	}
	cfg := jetstream.OrderedConsumerConfig{
		FilterSubjects: []string{subject},
		DeliverPolicy:  jetstream.DeliverNewPolicy,
	}
	if !since.IsZero() {
		cfg.DeliverPolicy, cfg.OptStartTime = jetstream.DeliverByStartTimePolicy, &since
	}
	cons, err := b.js.OrderedConsumer(ctx, streamName, cfg)
	if err != nil {
		return err
	}
	msgs, err := cons.Messages()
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
		if e, err := decode(msg.Data()); err == nil {
			hear(e)
		}
	}
}
