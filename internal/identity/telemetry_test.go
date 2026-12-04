package identity

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"uuid"

	"go.opentelemetry.io/otel"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/telemetry/telemetrytest"
)

// A sign-up writes down the trace it happened in, next to the events it
// adds and the workflow it asks for, so the work done later joins that trace.
// And nothing it records says who signed up: no address, no password, no token.
func TestSignUpKeepsItsTraceAndNothingPersonal(t *testing.T) {
	h, _ := newAuth(t)
	spans := telemetrytest.Spans(t)
	var lines bytes.Buffer
	h.log = logs.New(&lines, "identity", slog.LevelDebug)

	ctx, request := otel.Tracer("test").Start(t.Context(), "POST /v1/signup")
	id := uuid.NewV7().String()
	res, err := h.SignUp(ctx, &identityv1.SignUpRequest{
		Email: "ada-" + id + "@acme.test", Password: "correct-horse-battery",
		OrganizationName: "Acme Inc", OrganizationSlug: "t-" + id,
	})
	request.End()
	if err != nil {
		t.Fatal(err)
	}
	org := res.GetSession().GetOrganizationId()
	t.Cleanup(func() {
		h.store.db.Exec(t.Context(), "DELETE FROM workflow_starts WHERE organization_id = $1", org)
	})

	trace := request.SpanContext().TraceID().String()
	const kept = `SELECT trace FROM outbox WHERE tenant_id = $1
		UNION ALL SELECT trace FROM workflow_starts WHERE organization_id = $1`
	rows, err := h.store.db.Query(t.Context(), kept, org)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		var traceparent string
		if err := rows.Scan(&traceparent); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(traceparent, trace) {
			t.Fatalf("a row kept %q, want the sign-up's trace %s", traceparent, trace)
		}
		n++
	}
	if n < 2 {
		t.Fatalf("got %d rows with a trace, want the events and the workflow", n)
	}

	if len(spans.Ended()) < 5 {
		t.Fatalf("got %d spans, want the sign-up's queries", len(spans.Ended()))
	}
	telemetrytest.Clean(t, spans.Ended())
	for _, line := range strings.Split(strings.TrimSpace(lines.String()), "\n") {
		if telemetrytest.Personal(line) {
			t.Errorf("a log line says who signed up: %s", line)
		}
	}
}
