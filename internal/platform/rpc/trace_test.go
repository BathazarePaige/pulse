package rpc

import (
	"context"
	"testing"
	"uuid"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/platform/telemetry/telemetrytest"
)

// call makes one call to a stub service, as part of the trace in ctx.
func call(t *testing.T, ctx context.Context) {
	t.Helper()
	url, _ := serve(t, func(ctx context.Context) error { return nil })
	client := NewClient(identityv1connect.NewOrganizationServiceClient, url, quiet)
	if _, err := client.GetOrganization(ctx, &identityv1.GetOrganizationRequest{}); err != nil {
		t.Fatal(err)
	}
}

// upstream is a trace that a service before us started, and decided to keep or not.
func upstream(t *testing.T, kept bool) context.Context {
	var flags trace.TraceFlags
	if kept {
		flags = trace.FlagsSampled
	}
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1}, SpanID: trace.SpanID{1}, TraceFlags: flags, Remote: true})
	return trace.ContextWithRemoteSpanContext(signedBy(t, signer, acme), sc)
}

var acme = uuid.NewV7()

// One call, two services: the client's span is the request's child, the
// handler's is the client's, and all three share one trace.
func TestTraceCrossesACall(t *testing.T) {
	spans := telemetrytest.Spans(t)
	ctx, request := otel.Tracer("test").Start(signedBy(t, signer, acme), "request")
	call(t, ctx)
	request.End()
	client, handler := kind(spans, trace.SpanKindClient), kind(spans, trace.SpanKindServer)
	if client == nil || handler == nil {
		t.Fatalf("got %d spans, want a client's and a handler's", len(spans.Ended()))
	}
	if client.Parent().SpanID() != request.SpanContext().SpanID() ||
		handler.Parent().SpanID() != client.SpanContext().SpanID() {
		t.Fatal("the spans aren't each other's children")
	}
	if handler.SpanContext().TraceID() != request.SpanContext().TraceID() {
		t.Fatal("the handler's span is in a trace of its own")
	}
	if !hasTenant(handler, acme) {
		t.Fatalf("the handler's span doesn't name the tenant: %v", handler.Attributes())
	}
	telemetrytest.Clean(t, spans.Ended())
}

// The first service decides whether a trace is kept, and every service after
// it does what it decided, whatever its own sampler would say about a new one.
func TestTheFirstServiceDecides(t *testing.T) {
	keepAll := telemetrytest.Spans(t, sdktrace.ParentBased(sdktrace.AlwaysSample()))
	call(t, upstream(t, false))
	if n := len(keepAll.Ended()); n != 0 {
		t.Fatalf("a trace the first service dropped got %d spans after it", n)
	}
	keepNone := telemetrytest.Spans(t, sdktrace.ParentBased(sdktrace.NeverSample()))
	call(t, upstream(t, true))
	if n := len(keepNone.Ended()); n != 2 {
		t.Fatalf("a trace the first service kept got %d spans after it, want 2", n)
	}
}

func kind(rec *tracetest.SpanRecorder, k trace.SpanKind) sdktrace.ReadOnlySpan {
	for _, s := range rec.Ended() {
		if s.SpanKind() == k {
			return s
		}
	}
	return nil
}

func hasTenant(s sdktrace.ReadOnlySpan, org uuid.UUID) bool {
	for _, kv := range s.Attributes() {
		if kv.Key == "pulse.tenant" && kv.Value.AsString() == org.String() {
			return true
		}
	}
	return false
}
