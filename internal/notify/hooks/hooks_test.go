package hooks

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	webhooksv1 "github.com/dev-marker/pulse/gen/pulse/webhooks/v1"
	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/crypt/crypttest"
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/webhook"
)

var discard = slog.New(slog.DiscardHandler)

// acme is an organization as notify knows it, with nobody in it yet: what
// it's told goes nowhere. It returns Acme's ID, and a context that works as Acme.
func acme(t *testing.T, db *pgxpool.Pool) (uuid.UUID, context.Context) {
	t.Helper()
	org := uuid.NewV7()
	t.Cleanup(func() {
		// What a test queued is never sent by the next one.
		_, _ = db.Exec(context.Background(), "DELETE FROM webhook_queue WHERE tenant_id = $1", org)
	})
	ctx := audit.AsPerson(tenant.With(t.Context(), org), uuid.NewV7(), "ada@acme.test")
	const add = "INSERT INTO organizations (tenant_id, name) VALUES ($1, 'Acme Inc') RETURNING 1"
	query[int](t, ctx, db, add, org)
	return org, ctx
}

// news is one event for org, now, with msg in it.
func news(t *testing.T, org uuid.UUID, subject string, msg proto.Message) events.Event {
	t.Helper()
	payload, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	return events.Event{ID: uuid.NewV7(), Type: subject, Tenant: org, Time: now, Payload: payload}
}

// down is monitor's event that the shop is down.
func down(t *testing.T, org uuid.UUID) events.Event {
	now := time.Now().UTC()
	return news(t, org, events.MonitorDown, &monitorv1.MonitorDown{
		MonitorId: uuid.NewV7().String(), Name: "shop", Error: "answered 503, and up means a 2xx",
		Since: timestamppb.New(now.Add(-30 * time.Second)), CheckedAt: timestamppb.New(now),
	})
}

// handle hands e to a consumer called name, the way NATS would.
func handle(t *testing.T, db *pgxpool.Pool, name string, h events.Handler, e events.Event) {
	t.Helper()
	if _, err := events.NewConsumer(nil, db, name, e.Type, h, discard).Handle(t.Context(), e); err != nil {
		t.Fatal(err)
	}
}

// addEndpoint adds an endpoint at url that wants types, and returns its ID and secret.
func addEndpoint(
	t *testing.T, ctx context.Context, db *pgxpool.Pool, url string, types ...string,
) (string, string) {
	t.Helper()
	req := &webhooksv1.CreateEndpointRequest{Url: url, Types: types}
	res, err := NewHandler(db, keys(t), true, time.Minute).CreateEndpoint(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	return res.GetEndpoint().GetId(), res.GetSecret()
}

// keys are notify's data keys, in its real keys database.
func keys(t *testing.T) *crypt.Keys {
	return crypttest.Keys(t, "notify")
}

// query is one value, read as org.
func query[T any](t *testing.T, ctx context.Context, db *pgxpool.Pool, sql string, args ...any) T {
	t.Helper()
	var v T
	err := tenant.InTx(ctx, db, func(tx pgx.Tx) error { return tx.QueryRow(ctx, sql, args...).Scan(&v) })
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// An event handled twice is one message, with one delivery for each endpoint
// that wants it, queued once.
func TestDeliveriesExistOnce(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	addEndpoint(t, ctx, db, "https://hooks.acme.test/pulse")
	e := down(t, org)
	handle(t, db, "notify-webhooks", Handle, e)
	handle(t, db, "notify-webhooks", Handle, e)
	got := query[[]int64](t, ctx, db, `SELECT ARRAY[
		(SELECT count(*) FROM webhook_messages WHERE tenant_id = $1),
		(SELECT count(*) FROM webhook_deliveries WHERE tenant_id = $1),
		(SELECT count(*) FROM webhook_queue WHERE tenant_id = $1)]`, org)
	if !slices.Equal(got, []int64{1, 1, 1}) {
		t.Fatalf("got %v messages, deliveries and queued, want one of each", got)
	}
}

// Only the endpoints that want a type get it: one that names it, and one
// that names none, which wants them all.
func TestOnlySubscribedEndpoints(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	wantsDown, _ := addEndpoint(t, ctx, db, "https://pager.acme.test", MonitorDown)
	addEndpoint(t, ctx, db, "https://status.acme.test", MonitorUp)
	wantsAll, _ := addEndpoint(t, ctx, db, "https://chat.acme.test")
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	got := query[[]uuid.UUID](t, ctx, db,
		`SELECT array_agg(endpoint_id ORDER BY endpoint_id) FROM webhook_deliveries
		WHERE tenant_id = $1`, org)
	want := []uuid.UUID{uuid.MustParse(wantsDown), uuid.MustParse(wantsAll)}
	if !slices.Equal(got, want) {
		t.Fatalf("got deliveries to %v, want %v", got, want)
	}
}

// receiver is a customer's endpoint: it keeps what it's sent, and answers
// with status.
type receiver struct {
	mu       sync.Mutex
	status   int
	requests []*http.Request
	bodies   [][]byte
}

func (rc *receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.requests, rc.bodies = append(rc.requests, r), append(rc.bodies, body)
	if rc.status == 0 {
		rc.status = http.StatusNoContent
	}
	w.WriteHeader(rc.status)
}

// serve starts a receiver, and a sender that's allowed to reach it, and only it.
func serve(t *testing.T, db *pgxpool.Pool, rc http.Handler, plan Schedule) (*Sender, string) {
	t.Helper()
	srv := httptest.NewServer(rc)
	t.Cleanup(srv.Close)
	guard := egress.New(netip.MustParseAddrPort(srv.Listener.Addr().String()))
	return NewSender(db, keys(t), guard, plan, discard), srv.URL
}

var plan = Schedule{
	Retries: []time.Duration{5 * time.Second, 5 * time.Minute, 30 * time.Minute},
	Disable: 120 * time.Hour,
}

// round has a sender do one round, and says how many it sent.
func round(t *testing.T, s *Sender) int {
	t.Helper()
	n, err := s.Round(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// soon makes everything org has queued due now, as if its time had come.
func soon(t *testing.T, db *pgxpool.Pool, org uuid.UUID) {
	t.Helper()
	const now = "UPDATE webhook_queue SET due_at = now() WHERE tenant_id = $1"
	if _, err := db.Exec(t.Context(), now, org); err != nil {
		t.Fatal(err)
	}
}

// A message arrives signed with the endpoint's secret, with its ID, the time
// it was sent, and the body exactly as it was stored.
func TestSenderDelivers(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	rc := &receiver{}
	s, url := serve(t, db, rc, plan)
	_, secret := addEndpoint(t, ctx, db, url)
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	if n := round(t, s); n != 1 {
		t.Fatalf("sent %d, want 1", n)
	}
	if err := webhook.Verify(secret, rc.requests[0].Header, rc.bodies[0], time.Now()); err != nil {
		t.Fatal(err)
	}
	stored := query[[]byte](t, ctx, db, "SELECT body FROM webhook_messages WHERE tenant_id = $1", org)
	status := query[string](t, ctx, db, "SELECT status FROM webhook_deliveries WHERE tenant_id = $1", org)
	if string(stored) != string(rc.bodies[0]) || status != "delivered" {
		t.Fatalf("got %s, %s, want the stored body, delivered", rc.bodies[0], status)
	}
}

// A receiver that fails gets every retry, each one later than the one
// before, with jitter, and after the last one the delivery has failed.
func TestSenderBacksOff(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	s, url := serve(t, db, &receiver{status: http.StatusInternalServerError}, plan)
	addEndpoint(t, ctx, db, url)
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	for _, wait := range plan.Retries {
		soon(t, db, org)
		start := time.Now()
		round(t, s)
		due := query[time.Time](t, ctx, db, "SELECT due_at FROM webhook_queue WHERE tenant_id = $1", org)
		if got := due.Sub(start); got < wait*4/5-time.Second || got > wait*6/5+time.Second {
			t.Fatalf("the next try is in %s, want %s give or take a fifth", got, wait)
		}
	}
	soon(t, db, org)
	round(t, s)
	got := query[string](t, ctx, db, `SELECT d.status || ' ' || d.attempts || ' ' || count(a.*)
		FROM webhook_deliveries d JOIN webhook_attempts a ON a.delivery_id = d.id
		WHERE d.tenant_id = $1 GROUP BY d.id`, org)
	if got != "failed 4 4" {
		t.Fatalf("got %q, want failed after four attempts, each one in the log", got)
	}
}

// 410 Gone turns the endpoint off at once, and its owner hears why.
func TestGoneTurnsTheEndpointOff(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	s, url := serve(t, db, &receiver{status: http.StatusGone}, plan)
	id, _ := addEndpoint(t, ctx, db, url)
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	round(t, s)
	why := query[string](t, ctx, db, "SELECT disabled_why FROM webhook_endpoints WHERE id = $1", id)
	queued := query[int](t, ctx, db, "SELECT count(*) FROM webhook_queue WHERE tenant_id = $1", org)
	told := query[[]string](t, ctx, db, `SELECT array_agg(data->>'Why') FROM notifications
		WHERE tenant_id = $1 AND kind = 'endpoint_disabled'`, org)
	if why != "it answered 410 Gone" || queued != 0 || !slices.Equal(told, []string{why}) {
		t.Fatalf("got %q, %d queued, told %q", why, queued, told)
	}
}

// An endpoint that has failed every attempt for long enough is turned off.
func TestFailingTooLongTurnsTheEndpointOff(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	s, url := serve(t, db, &receiver{status: http.StatusServiceUnavailable}, Schedule{
		Retries: plan.Retries, Disable: time.Hour,
	})
	id, _ := addEndpoint(t, ctx, db, url)
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	round(t, s)
	const on = "SELECT disabled_at IS NULL FROM webhook_endpoints WHERE id = $1"
	if !query[bool](t, ctx, db, on, id) {
		t.Fatal("one failure turned it off")
	}
	query[int](t, ctx, db, `UPDATE webhook_endpoints SET failing_since = now() - interval '61 minutes'
		WHERE tenant_id = $1 RETURNING 1`, org)
	soon(t, db, org)
	round(t, s)
	why := query[string](t, ctx, db, "SELECT disabled_why FROM webhook_endpoints WHERE id = $1", id)
	if why != "every attempt for 1h1m0s has failed" {
		t.Fatalf("got %q, want it turned off", why)
	}
}

// A message sent again has the same ID and the same body: a receiver that
// keeps the IDs it has seen knows it's the one it has.
func TestResend(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	rc := &receiver{}
	s, url := serve(t, db, rc, plan)
	id, _ := addEndpoint(t, ctx, db, url)
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	round(t, s)
	msg := query[uuid.UUID](t, ctx, db, "SELECT id FROM webhook_messages WHERE tenant_id = $1", org)
	req := &webhooksv1.ResendRequest{EndpointId: id, MessageId: msg.String()}
	if _, err := NewHandler(db, keys(t), true, time.Minute).Resend(ctx, req); err != nil {
		t.Fatal(err)
	}
	round(t, s)
	first, again := rc.requests[0].Header, rc.requests[len(rc.requests)-1].Header
	if len(rc.requests) != 2 || first.Get("webhook-id") != again.Get("webhook-id") ||
		string(rc.bodies[0]) != string(rc.bodies[1]) {
		t.Fatalf("got %d requests, want the same message twice", len(rc.requests))
	}
}

// Everything that failed since a moment goes again, and nothing before it.
func TestRecover(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	s, url := serve(t, db, &receiver{status: http.StatusGone}, plan)
	id, _ := addEndpoint(t, ctx, db, url)
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	since := query[time.Time](t, ctx, db, "SELECT clock_timestamp()") // the database's clock
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	round(t, s) // a 410: all three fail, and the endpoint is off
	h := NewHandler(db, keys(t), true, time.Minute)
	if _, err := h.EnableEndpoint(ctx, &webhooksv1.EnableEndpointRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	res, err := h.Recover(ctx, &webhooksv1.RecoverRequest{EndpointId: id, Since: timestamppb.New(since)})
	if err != nil || res.GetMessages() != 2 {
		t.Fatalf("got %v, %v, want the two since then", res, err)
	}
}

// While a secret is rotated, every request is signed with both: a receiver
// that has either one accepts it.
func TestRotationSignsWithBoth(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	rc := &receiver{}
	s, url := serve(t, db, rc, plan)
	id, old := addEndpoint(t, ctx, db, url)
	h := NewHandler(db, keys(t), true, time.Minute)
	res, err := h.RotateSecret(ctx, &webhooksv1.RotateSecretRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	round(t, s)
	for _, secret := range []string{old, res.GetSecret()} {
		if err := webhook.Verify(secret, rc.requests[0].Header, rc.bodies[0], time.Now()); err != nil {
			t.Fatalf("%s: %v", rc.requests[0].Header.Get("webhook-signature"), err)
		}
	}
}

// A redirect is an answer, and it isn't followed: a webhook never goes
// anywhere its endpoint doesn't say.
func TestRedirectIsNotFollowed(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	elsewhere := &receiver{}
	inside := httptest.NewServer(elsewhere)
	defer inside.Close()
	s, url := serve(t, db, http.RedirectHandler(inside.URL, http.StatusTemporaryRedirect), plan)
	addEndpoint(t, ctx, db, url)
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	round(t, s)
	code := query[int](t, ctx, db, "SELECT status_code FROM webhook_attempts WHERE tenant_id = $1", org)
	if code != http.StatusTemporaryRedirect || len(elsewhere.requests) != 0 {
		t.Fatalf("got %d, and %d requests elsewhere", code, len(elsewhere.requests))
	}
}

// An endpoint whose address is inside our network is refused by the guard,
// and the log says why.
func TestInsideAddressIsRefused(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ctx := acme(t, db)
	rc := &receiver{}
	srv := httptest.NewServer(rc)
	defer srv.Close()
	s := NewSender(db, keys(t), egress.New(), plan, discard)
	addEndpoint(t, ctx, db, srv.URL)
	handle(t, db, "notify-webhooks", Handle, down(t, org))
	round(t, s)
	why := query[string](t, ctx, db, "SELECT error FROM webhook_attempts WHERE tenant_id = $1", org)
	if why != "refused: 127.0.0.1 is loopback" || len(rc.requests) != 0 {
		t.Fatalf("got %q, and %d requests", why, len(rc.requests))
	}
}
