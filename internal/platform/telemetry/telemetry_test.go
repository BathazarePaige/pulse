package telemetry

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/telemetry/telemetrytest"
)

var discard = slog.New(slog.DiscardHandler)

// Without a collector, nothing is recorded and nothing is sent.
func TestOffWithoutACollector(t *testing.T) {
	stop := Start(config.Config{Service: "test"}, discard)
	defer stop()
	if _, on := otel.GetTracerProvider().(*sdktrace.TracerProvider); on {
		t.Fatal("telemetry is on without a collector")
	}
	_, span := otel.Tracer("test").Start(context.Background(), "work")
	if span.IsRecording() {
		t.Fatal("a span is recorded with telemetry off")
	}
}

// A collector that's away costs a service nothing: spans end at once, and
// stopping gives up after its few seconds.
func TestACollectorThatIsAway(t *testing.T) {
	before := otel.GetTracerProvider()
	defer otel.SetTracerProvider(before)
	stop := Start(config.Config{Service: "test", TelemetryURL: "http://127.0.0.1:1", TraceRatio: 1}, discard)
	start := time.Now()
	for range 1000 {
		_, span := otel.Tracer("test").Start(context.Background(), "work")
		span.End()
	}
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Fatalf("a thousand spans took %s with the collector away", took)
	}
	start = time.Now()
	stop()
	if took := time.Since(start); took > 7*time.Second {
		t.Fatalf("stopping took %s", took)
	}
}

// Who we are is the service and its version, and nothing about the computer.
func TestIdentitySaysNothingAboutTheComputer(t *testing.T) {
	got := map[string]bool{}
	for _, kv := range identity("billing", "").Attributes() {
		got[string(kv.Key)] = true
	}
	if len(got) != 2 || !got["service.name"] || !got["service.version"] {
		t.Fatalf("got %v, want service.name and service.version only", got)
	}
}

// In a cluster, each copy says which one it is, and the release comes from the build.
func TestIdentityOfACopy(t *testing.T) {
	Version = "v1.4.0"
	defer func() { Version = "" }()
	got := map[string]string{}
	for _, kv := range identity("billing", "billing-7d9f-x2k4q").Attributes() {
		got[string(kv.Key)] = kv.Value.AsString()
	}
	if got["service.instance.id"] != "billing-7d9f-x2k4q" || got["service.version"] != "v1.4.0" {
		t.Fatalf("got %v", got)
	}
}

// A trace written down as a traceparent comes back as the same trace.
func TestTraceparent(t *testing.T) {
	spans := telemetrytest.Spans(t)
	ctx, parent := otel.Tracer("test").Start(context.Background(), "request")
	written := Traceparent(ctx)
	parent.End()

	_, child := otel.Tracer("test").Start(Resume(context.Background(), written), "later")
	child.End()
	ended := spans.Ended()
	if ended[1].Parent().SpanID() != ended[0].SpanContext().SpanID() ||
		ended[1].SpanContext().TraceID() != ended[0].SpanContext().TraceID() {
		t.Fatal("the work done later isn't the request's child")
	}
	if Traceparent(context.Background()) != "" || Resume(context.Background(), "") == nil {
		t.Fatal("no trace should write and read as nothing")
	}
}
