package telemetry

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

var tracer = otel.Tracer("github.com/dev-marker/pulse/internal/platform/telemetry")

// Queries is a pgx tracer: one span for each query a request makes.
func Queries() pgx.QueryTracer {
	return queries{}
}

type queries struct{}

func (queries) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	// A query on its own isn't a story. Only one that's part of a trace gets a span.
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ctx
	}
	ctx, _ = tracer.Start(ctx, queryName(q.SQL), trace.WithSpanKind(trace.SpanKindClient))
	return ctx
}

func (queries) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryEndData) {
	span := trace.SpanFromContext(ctx)
	if q.Err != nil {
		span.SetStatus(codes.Error, q.Err.Error())
	}
	span.End()
}

// queryName is what a query is called: the name sqlc gives it, else its first
// word. Never the SQL itself, and never its values: those are the customer's.
func queryName(sql string) string {
	sql = strings.TrimSpace(sql)
	if rest, ok := strings.CutPrefix(sql, "-- name: "); ok {
		name, _, _ := strings.Cut(rest, " ")
		return name
	}
	word, _, _ := strings.Cut(sql, " ")
	return strings.ToUpper(word)
}
