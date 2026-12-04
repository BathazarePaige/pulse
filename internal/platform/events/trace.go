package events

import (
	"context"
	"net/http"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

var tracer = otel.Tracer("github.com/dev-marker/pulse/internal/platform/events")

// headers lets OpenTelemetry read and write a NATS message's headers, which
// are HTTP's headers by another name.
func headers(h nats.Header) propagation.HeaderCarrier {
	return propagation.HeaderCarrier(http.Header(h))
}

// tracedBy is the trace a message's headers say it was published in: the
// context to start a consumer's span in. Without one it's ctx as it was.
func tracedBy(ctx context.Context, h nats.Header) context.Context {
	return otel.GetTextMapPropagator().Extract(ctx, headers(h))
}

// linksOf links a batch to every trace its messages were published in. A batch
// has many causes, so it starts a trace of its own, and points at each of them.
func linksOf(msgs []jetstream.Msg) []trace.Link {
	var links []trace.Link
	for _, msg := range msgs {
		sc := trace.SpanContextFromContext(tracedBy(context.Background(), msg.Headers()))
		if sc.IsValid() {
			links = append(links, trace.Link{SpanContext: sc})
		}
	}
	return links
}

// consuming starts the span of one delivery, as a child of the publish, in
// the trace the message was published in. A message from outside any trace
// gets no span: there's no story for it to be part of.
func consuming(ctx context.Context, msg jetstream.Msg, name string) (context.Context, trace.Span) {
	ctx = tracedBy(ctx, msg.Headers())
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ctx, trace.SpanFromContext(ctx)
	}
	return tracer.Start(ctx, name, trace.WithSpanKind(trace.SpanKindConsumer))
}
