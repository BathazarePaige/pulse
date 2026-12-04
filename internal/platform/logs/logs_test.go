package logs

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel"

	"github.com/dev-marker/pulse/internal/platform/telemetry/telemetrytest"
)

// A line written inside a span names its trace and its span. A line written
// outside one names neither, rather than a trace of zeros.
func TestLinesCarryTheirTrace(t *testing.T) {
	telemetrytest.Spans(t)
	var out bytes.Buffer
	log := New(&out, "test", slog.LevelInfo)
	ctx, span := otel.Tracer("test").Start(context.Background(), "request")
	log.InfoContext(ctx, "inside")
	span.End()
	log.InfoContext(context.Background(), "outside")

	var inside, outside map[string]any
	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	if len(lines) != 2 || json.Unmarshal(lines[0], &inside) != nil || json.Unmarshal(lines[1], &outside) != nil {
		t.Fatalf("got %s", out.String())
	}
	sc := span.SpanContext()
	if inside["trace_id"] != sc.TraceID().String() || inside["span_id"] != sc.SpanID().String() {
		t.Fatalf("got %v, want trace %s and span %s", inside, sc.TraceID(), sc.SpanID())
	}
	if _, ok := outside["trace_id"]; ok {
		t.Fatalf("a line outside any span has a trace: %v", outside)
	}
	if inside["service"] != "test" {
		t.Fatalf("got %v, want the service's name on every line", inside)
	}
}
