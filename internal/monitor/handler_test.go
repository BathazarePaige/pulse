package monitor

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/monitor/migrations"
	"github.com/dev-marker/pulse/internal/monitor/probe"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/rpc/rpctest"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/tenant/tenanttest"
)

// newHandler returns a handler on the Compose database, with a prober that may
// visit allowed and nothing else.
func newHandler(t *testing.T, allowed ...netip.AddrPort) *Handler {
	t.Helper()
	db := pgtest.Open(t, "monitor", migrations.FS)
	return NewHandler(NewStore(db), probe.New(egress.New(allowed...)), generous)
}

// as returns a context that works for a new tenant, as one of its people.
// Its monitors are deleted when the test ends.
func as(t *testing.T, h *Handler) context.Context {
	t.Helper()
	org := uuid.NewV7()
	t.Cleanup(func() {
		ctx := audit.AsPulse(tenant.With(context.Background(), org), "test")
		monitors, _ := h.store.List(ctx, uuid.Nil(), 100)
		for _, m := range monitors {
			_ = h.store.Delete(ctx, m.ID)
		}
		// What a test's checks announced never reaches a relay.
		_, _ = h.store.db.Exec(ctx, "UPDATE outbox SET published_at = now() WHERE tenant_id = $1", org)
	})
	return audit.AsPerson(tenant.With(t.Context(), org), uuid.NewV7(), "ada@acme.test")
}

// A monitor, from the day it's made to the day it's deleted.
func TestMonitorLifecycle(t *testing.T) {
	h := newHandler(t)
	acme, globex := as(t, h), as(t, h)

	create := &monitorv1.CreateMonitorRequest{Name: "Acme's shop", Url: "https://shop.acme.test/health"}
	created, err := h.CreateMonitor(acme, create)
	if err != nil {
		t.Fatal(err)
	}
	m := created.GetMonitor()
	if m.GetStatus() != StatusUnknown || m.GetIntervalSeconds() != 60 || m.GetTimeoutSeconds() != 10 ||
		m.GetPaused() || m.GetCheckedAt() != nil {
		t.Fatalf("got %v, want a new monitor with the defaults", m)
	}
	_, err = h.CreateMonitor(acme, &monitorv1.CreateMonitorRequest{Name: "Files", Url: "ftp://acme.test"})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("got %v, want invalid_argument", err)
	}

	update := &monitorv1.UpdateMonitorRequest{
		Id: m.GetId(), Name: "The shop", Url: "https://shop.acme.test/", IntervalSeconds: 300,
	}
	updated, err := h.UpdateMonitor(acme, update)
	if u := updated.GetMonitor(); err != nil || u.GetName() != "The shop" || u.GetIntervalSeconds() != 300 {
		t.Fatalf("got %v, %v", updated, err)
	}
	paused, err := h.PauseMonitor(acme, &monitorv1.PauseMonitorRequest{Id: m.GetId()})
	if err != nil || !paused.GetMonitor().GetPaused() {
		t.Fatalf("got %v, %v, want it paused", paused, err)
	}
	resumed, err := h.ResumeMonitor(acme, &monitorv1.ResumeMonitorRequest{Id: m.GetId()})
	if err != nil || resumed.GetMonitor().GetPaused() {
		t.Fatalf("got %v, %v, want it back on", resumed, err)
	}

	// To Globex, Acme's monitor doesn't exist: not to read, and not to change.
	missing := func(what string, err error) {
		t.Helper()
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("Globex %s Acme's monitor: got %v, want not_found", what, err)
		}
	}
	_, err = h.GetMonitor(globex, &monitorv1.GetMonitorRequest{Id: m.GetId()})
	missing("reads", err)
	update.Name = "Globex was here"
	_, err = h.UpdateMonitor(globex, update)
	missing("changes", err)
	_, err = h.PauseMonitor(globex, &monitorv1.PauseMonitorRequest{Id: m.GetId()})
	missing("pauses", err)
	_, err = h.RunCheck(globex, &monitorv1.RunCheckRequest{MonitorId: m.GetId()})
	missing("checks", err)
	_, err = h.ListChecks(globex, &monitorv1.ListChecksRequest{MonitorId: m.GetId()})
	missing("reads the checks of", err)
	_, err = h.DeleteMonitor(globex, &monitorv1.DeleteMonitorRequest{Id: m.GetId()})
	missing("deletes", err)
	list, err := h.ListMonitors(globex, &monitorv1.ListMonitorsRequest{})
	if err != nil || len(list.GetMonitors()) != 0 {
		t.Fatalf("Globex lists %v, %v", list, err)
	}

	if _, err := h.DeleteMonitor(acme, &monitorv1.DeleteMonitorRequest{Id: m.GetId()}); err != nil {
		t.Fatal(err)
	}
	_, err = h.GetMonitor(acme, &monitorv1.GetMonitorRequest{Id: m.GetId()})
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("got %v, want it gone", err)
	}
}

// A check by hand: the visit, the stored result, and the monitor's status,
// against a site that's up, then down, and then gone.
func TestRunCheck(t *testing.T) {
	answer := http.StatusOK
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(answer)
	}))
	defer site.Close()
	h := newHandler(t, netip.MustParseAddrPort(site.Listener.Addr().String()))
	acme := as(t, h)

	shop := &monitorv1.CreateMonitorRequest{Name: "Acme's shop", Url: site.URL}
	created, err := h.CreateMonitor(acme, shop)
	if err != nil {
		t.Fatal(err)
	}
	id := created.GetMonitor().GetId()
	status := func() string {
		t.Helper()
		got, err := h.GetMonitor(acme, &monitorv1.GetMonitorRequest{Id: id})
		if err != nil {
			t.Fatal(err)
		}
		return got.GetMonitor().GetStatus()
	}

	run, err := h.RunCheck(acme, &monitorv1.RunCheckRequest{MonitorId: id})
	check := run.GetCheck()
	if err != nil || !check.GetUp() || check.GetStatusCode() != 200 || check.GetTotal().AsDuration() <= 0 ||
		check.GetRemoteAddress() != site.Listener.Addr().String() || status() != StatusUp {
		t.Fatalf("got %v, %v, and the monitor is %s", check, err, status())
	}

	// One failed check is a blip, not an outage: the monitor stays up.
	answer = http.StatusInternalServerError
	run, err = h.RunCheck(acme, &monitorv1.RunCheckRequest{MonitorId: id})
	if err != nil || run.GetCheck().GetUp() || run.GetCheck().GetError() == "" || status() != StatusUp {
		t.Fatalf("got %v, %v, and the monitor is %s", run, err, status())
	}

	// An address inside our own network is a result too: down, and why.
	inside := &monitorv1.CreateMonitorRequest{Name: "identity", Url: "http://localhost:8081/healthz"}
	internal, err := h.CreateMonitor(acme, inside)
	if err != nil {
		t.Fatal(err)
	}
	run, err = h.RunCheck(acme, &monitorv1.RunCheckRequest{MonitorId: internal.GetMonitor().GetId()})
	if err != nil || run.GetCheck().GetUp() || run.GetCheck().GetRemoteAddress() != "" {
		t.Fatalf("got %v, %v, want it refused", run, err)
	}

	// The newest check comes first.
	list, err := h.ListChecks(acme, &monitorv1.ListChecksRequest{MonitorId: id})
	if err != nil || len(list.GetChecks()) != 2 || list.GetChecks()[0].GetStatusCode() != 500 ||
		list.GetChecks()[1].GetStatusCode() != 200 {
		t.Fatalf("got %v, %v, want the 500 and then the 200", list, err)
	}
	_, err = h.ListChecks(acme, &monitorv1.ListChecksRequest{MonitorId: id, PageSize: 500})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("got %v, want invalid_argument", err)
	}
}

// An event is added when a monitor is down, two failed checks in a row, and
// when it comes back. One failure on its own is no news, and neither is a
// check that finds what the last one found.
func TestStatusChangeAddsAnEvent(t *testing.T) {
	h := newHandler(t)
	acme := as(t, h)
	org, _ := tenant.From(acme)
	shop, _ := valid(Settings{Name: "Acme's shop", URL: "https://shop.acme.test"})
	m, err := h.store.Create(acme, shop, plenty)
	if err != nil {
		t.Fatal(err)
	}
	up := probe.Result{Up: true, StatusCode: 200}
	down := probe.Result{StatusCode: 500, Error: "answered 500, and up means a 2xx"}
	steps := []struct {
		found probe.Result
		want  []string // every event so far
	}{
		{up, nil},                            // the first check, and all is well
		{down, nil},                          // one failure: it may be a blip
		{down, []string{events.MonitorDown}}, // two in a row: it's down
		{down, []string{events.MonitorDown}}, // still down, and we've said so
		{up, []string{events.MonitorDown, events.MonitorUp}},
	}
	start := time.Now().UTC()
	for i, step := range steps {
		step.found.StartedAt = start.Add(time.Duration(i) * time.Minute)
		if _, err := h.store.Record(acme, m.ID, nil, step.found); err != nil {
			t.Fatal(err)
		}
		const types = "SELECT type FROM outbox WHERE tenant_id = $1 AND type NOT IN ($2, $3) ORDER BY id"
		rows, _ := h.store.db.Query(t.Context(), types, org, events.MonitorUsage, events.MonitorAudit)
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || !slices.Equal(got, step.want) {
			t.Fatalf("after check %d: got %v, %v, want %v", i+1, got, err, step.want)
		}
	}

	// The event says which monitor, and why. It doesn't carry the address.
	var payload []byte
	const first = "SELECT payload FROM outbox WHERE tenant_id = $1 AND type = $2 ORDER BY id LIMIT 1"
	if err := h.store.db.QueryRow(t.Context(), first, org, events.MonitorDown).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var went monitorv1.MonitorDown
	if err := proto.Unmarshal(payload, &went); err != nil || went.GetMonitorId() != m.ID.String() ||
		went.GetName() != "Acme's shop" || went.GetError() != down.Error {
		t.Fatalf("got %v, %v", &went, err)
	}
	// It's been down since the first of the two, a minute before we were sure.
	if since := went.GetSince().AsTime(); !since.Equal(start.Add(time.Minute)) {
		t.Fatalf("down since %v, want the first failed check, at %v", since, start.Add(time.Minute))
	}
}

// A result that arrives late doesn't turn the status back.
func TestOldResultKeepsStatus(t *testing.T) {
	h := newHandler(t)
	acme := as(t, h)
	shop, _ := valid(Settings{Name: "Acme's shop", URL: "https://shop.acme.test"})
	m, err := h.store.Create(acme, shop, plenty)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, at := range []time.Time{now.Add(-time.Second), now} {
		down := probe.Result{StartedAt: at, Error: "answered 500, and up means a 2xx"}
		if _, err := h.store.Record(acme, m.ID, nil, down); err != nil {
			t.Fatal(err)
		}
	}
	earlier := probe.Result{StartedAt: now.Add(-time.Minute), Up: true, StatusCode: 200}
	if _, err := h.store.Record(acme, m.ID, nil, earlier); err != nil {
		t.Fatal(err)
	}
	got, err := h.store.Monitor(acme, m.ID)
	if err != nil || got.Status != StatusDown {
		t.Fatalf("got %s, %v, want it still down", got.Status, err)
	}
	// And a result for a monitor that was deleted meanwhile has nowhere to go.
	if err := h.store.Delete(acme, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Record(acme, m.ID, nil, earlier); err != ErrNotFound {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

// Tenant a tries every way to reach tenant b's rows, in SQL, as the role the
// service uses. Once for each of monitor's two tables.
func TestTenantTablesDoNotLeak(t *testing.T) {
	h := newHandler(t)
	tables := map[string]string{
		"monitors": `INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds)
			VALUES ($1, 'shop', 'https://shop.acme.test', 60, 10) RETURNING id`,
		// A result needs a monitor of the same tenant, so the statement makes one first.
		"check_results": `WITH m AS (
				INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds)
				VALUES ($1, 'shop', 'https://shop.acme.test', 60, 10) RETURNING id)
			INSERT INTO check_results (tenant_id, monitor_id, started_at, due_at, up)
			SELECT $1, id, now(), now(), true FROM m RETURNING id`,
		"idempotency_keys": `INSERT INTO idempotency_keys (tenant_id, key, fingerprint)
			VALUES ($1, 'a key', '\x00') RETURNING id`,
	}
	for table, insert := range tables {
		t.Run(table, func(t *testing.T) {
			acme, _ := tenant.From(as(t, h))
			globex, _ := tenant.From(as(t, h))
			tenanttest.NoLeak(t, h.store.db, table, insert, acme, globex)
		})
	}
}

// Every call monitor offers must refuse a caller with no token.
func TestEveryCallNeedsAToken(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	srv := server.New(log)
	Mount(srv, nil, rpc.HandlerOptions(log, authn.NewVerifier(authn.Keys{})))
	rpctest.RequireToken(t, srv, "pulse.monitor.v1")
}

// Every call says who may make it, and every role gets what the contract says.
func TestPermissionMatrix(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	signer := authn.NewSigner(authn.NewKey())
	srv := server.New(log)
	Mount(srv, newHandler(t), rpc.HandlerOptions(log, authn.NewVerifier(signer.Keys())))
	rpctest.Matrix(t, srv, signer, "pulse.monitor.v1")
}
