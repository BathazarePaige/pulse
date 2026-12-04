package gateway

import (
	"context"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/dev-marker/pulse/internal/platform/rpc"
)

// observe gives every request an ID of our own, a span, and one log line when
// it's done. It's the start of the trace, and the number our objective counts.
// Where the request came from goes with it to every service it reaches.
func (a *API) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, id := time.Now(), rpc.NewRequestID()
		// A trace starts here, at the door, whatever a caller sends us.
		ctx, span := tracer.Start(r.Context(), r.Method, trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		w.Header().Set(rpc.HeaderRequestID, id)
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		ctx = rpc.WithOrigin(ctx, a.origin(r))
		// One deadline for the whole request: every call it makes carries what's left.
		ctx, cancel := context.WithTimeout(ctx, a.budget(r))
		defer cancel()
		r = r.WithContext(rpc.WithRequestID(ctx, id))
		next.ServeHTTP(rec, r)

		took := time.Since(start)
		// The route the request matched, like /v1/monitors/{id}: a name for
		// every request of that kind, where the path would be one per monitor.
		_, route, _ := strings.Cut(r.Pattern, " ")
		span.SetName(r.Method + " " + route)
		span.SetAttributes(attribute.String("pulse.request_id", id), semconv.HTTPRoute(route),
			semconv.HTTPResponseStatusCode(rec.status))
		if rec.status >= 500 {
			span.SetStatus(codes.Error, http.StatusText(rec.status))
		}
		requests.Record(ctx, took.Seconds(), metric.WithAttributes(semconv.HTTPRoute(route),
			semconv.HTTPRequestMethodKey.String(r.Method), semconv.HTTPResponseStatusCode(rec.status)))
		a.log.InfoContext(ctx, "http", "method", r.Method, "path", r.URL.Path,
			"status", rec.status, "ms", took.Milliseconds(), "request_id", id)
	})
}

var (
	tracer = otel.Tracer("github.com/dev-marker/pulse/internal/gateway")
	// requests is how long each request took, by route and status. Its edges
	// are the answers we care about: 300 ms is our objective's line.
	requests, _ = otel.Meter("github.com/dev-marker/pulse/internal/gateway").Float64Histogram(
		"http.server.request.duration", metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.05, 0.1, 0.3, 1, 3))
)

// origin is where a request came from: the address we worked out ourselves,
// and the first 200 bytes of what the client says it is. Neither comes from
// the body, and nothing behind us decides anything on them.
func (a *API) origin(r *http.Request) rpc.Origin {
	client := r.UserAgent()
	if len(client) > 200 {
		client = client[:200]
	}
	o := rpc.Origin{Client: client}
	if addr := a.client(r); addr.IsValid() {
		o.Address = addr.String()
	}
	return o
}

// recorder remembers the status a handler wrote, for the log line.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the real writer, to flush a stream.
func (r *recorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
