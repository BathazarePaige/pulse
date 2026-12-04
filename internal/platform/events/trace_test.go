package events

import (
	"testing"
	"time"
	"uuid"

	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/dev-marker/pulse/internal/platform/telemetry"
	"github.com/dev-marker/pulse/internal/platform/telemetry/telemetrytest"
)

// An event takes its trace across the bus: it's published as the request's
// child, and handled as the publish's. A second delivery is the publish's
// child too, never the first try's, so a trace has one shape however many
// times a message comes.
func TestTraceCrossesTheBus(t *testing.T) {
	bus := connect(t)
	spans := telemetrytest.Spans(t)
	ctx, request := otel.Tracer("test").Start(t.Context(), "request")
	request.End()
	subject := "pulse.test." + uuid.NewV7().String()
	e := Event{ID: uuid.NewV7(), Type: subject, Tenant: uuid.NewV7(), Time: time.Now().UTC(),
		Trace: telemetry.Traceparent(ctx)}
	if err := bus.publish(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	cons, err := bus.js.CreateOrUpdateConsumer(t.Context(), streamName, jetstream.ConsumerConfig{
		FilterSubject: subject, AckPolicy: jetstream.AckExplicitPolicy})
	if err != nil {
		t.Fatal(err)
	}
	for try := range 2 {
		msg, err := cons.Next(jetstream.FetchMaxWait(5 * time.Second))
		if err != nil {
			t.Fatal(err)
		}
		_, span := consuming(t.Context(), msg, "test")
		span.End()
		if try == 0 {
			_ = msg.Nak() // the handler failed: it comes again
		} else {
			_ = msg.Ack()
		}
	}

	var publish trace.SpanContext
	var handled []trace.SpanContext
	for _, s := range spans.Ended() {
		switch s.SpanKind() {
		case trace.SpanKindProducer:
			publish = s.SpanContext()
			if s.Parent().SpanID() != request.SpanContext().SpanID() {
				t.Fatal("the publish isn't the request's child")
			}
		case trace.SpanKindConsumer:
			handled = append(handled, s.Parent())
		}
	}
	if len(handled) != 2 {
		t.Fatalf("got %d deliveries with a span, want 2", len(handled))
	}
	for _, parent := range handled {
		if parent.SpanID() != publish.SpanID() || parent.TraceID() != request.SpanContext().TraceID() {
			t.Fatal("a delivery isn't the publish's child, in the request's trace")
		}
	}
}

// An event written outside any trace is published, and handled, without one.
func TestNoTraceNoSpans(t *testing.T) {
	bus := connect(t)
	spans := telemetrytest.Spans(t)
	subject := "pulse.test." + uuid.NewV7().String()
	e := Event{ID: uuid.NewV7(), Type: subject, Tenant: uuid.NewV7(), Time: time.Now().UTC()}
	if err := bus.publish(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	if n := len(spans.Ended()); n != 0 {
		t.Fatalf("got %d spans for an event outside any trace", n)
	}
}

// The waiting gauge says how many messages a consumer has still to finish.
func TestWaitingGauge(t *testing.T) {
	bus := connect(t)
	metrics := telemetrytest.Metrics(t)
	subject, name := "pulse.test."+uuid.NewV7().String(), "test-"+uuid.NewV7().String()
	_, err := bus.js.CreateOrUpdateConsumer(t.Context(), streamName, jetstream.ConsumerConfig{
		Durable: name, FilterSubject: subject, AckPolicy: jetstream.AckExplicitPolicy})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bus.js.DeleteConsumer(t.Context(), streamName, name) })
	send(t, bus, subject, 3)
	defer bus.report(streamName, name)()
	if got := telemetrytest.Gauge(t, metrics, "pulse.events.waiting",
		attribute.String("consumer", name)); got != 3 {
		t.Fatalf("got %v waiting, want 3", got)
	}
}
