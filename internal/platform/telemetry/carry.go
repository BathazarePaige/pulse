package telemetry

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// Traceparent is the trace that ctx is part of, written the way the W3C header
// writes it, for work that leaves the request to happen later: an outbox row, a
// workflow to start. It's empty when ctx has no trace.
func Traceparent(ctx context.Context) string {
	c := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, c)
	return c.Get("traceparent")
}

// Resume returns ctx as part of the trace that traceparent names, so the next
// span started from it is that trace's child.
func Resume(ctx context.Context, traceparent string) context.Context {
	if traceparent == "" {
		return ctx
	}
	c := propagation.MapCarrier{"traceparent": traceparent}
	return otel.GetTextMapPropagator().Extract(ctx, c)
}
