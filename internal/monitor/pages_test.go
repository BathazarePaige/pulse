package monitor

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// addChecks gives a monitor n new checks, the way a prober would.
func addChecks(t *testing.T, h *Handler, ctx context.Context, monitorID string, n int) {
	t.Helper()
	err := tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		_, err := tx.Exec(ctx, `INSERT INTO check_results (tenant_id, monitor_id, started_at, due_at, up)
			SELECT $1, $2, now(), now() - n * interval '1 millisecond', true
			FROM generate_series(1, $3) AS n`, org, monitorID, n)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Pages of checks, newest first, while new checks keep arriving: nothing is
// seen twice, and nothing is skipped. An offset would have shown a check
// twice, once for every new one.
func TestCheckPages(t *testing.T) {
	h := newHandler(t)
	acme := as(t, h)
	m, err := h.CreateMonitor(acme, &monitorv1.CreateMonitorRequest{Name: "Acme shop", Url: shop})
	if err != nil {
		t.Fatal(err)
	}
	id := m.GetMonitor().GetId()
	addChecks(t, h, acme, id, 25)

	seen, token, pages := map[string]bool{}, "", 0
	var last string
	for {
		req := &monitorv1.ListChecksRequest{MonitorId: id, PageSize: 10, PageToken: token}
		page, err := h.ListChecks(acme, req)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range page.GetChecks() {
			if seen[c.GetId()] || last != "" && c.GetId() > last {
				t.Fatalf("page %d: %s is a repeat, or out of order", pages+1, c.GetId())
			}
			seen[c.GetId()], last = true, c.GetId()
		}
		pages++
		addChecks(t, h, acme, id, 3) // newer than every page, so no page shifts
		if token = page.GetNextPageToken(); token == "" {
			break
		}
	}
	if len(seen) != 25 || pages != 3 {
		t.Fatalf("got %d checks in %d pages, want the 25 that were there, in 3", len(seen), pages)
	}

	// A page has a cap, and a token is one we gave out or nothing at all.
	for _, req := range []*monitorv1.ListChecksRequest{
		{MonitorId: id, PageSize: 101},
		{MonitorId: id, PageToken: "bm90LWEtdG9rZW4"},
		{MonitorId: id, PageToken: "%%%"},
	} {
		if _, err := h.ListChecks(acme, req); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%v: got %v, want invalid_argument", req, err)
		}
	}
}

// Monitors come oldest first, and the last page has no token.
func TestMonitorPages(t *testing.T) {
	h := newHandler(t)
	acme := as(t, h)
	for range 5 {
		req := &monitorv1.CreateMonitorRequest{Name: "Acme", Url: shop}
		if _, err := h.CreateMonitor(acme, req); err != nil {
			t.Fatal(err)
		}
	}
	var all []string
	token := ""
	for range 3 {
		page, err := h.ListMonitors(acme, &monitorv1.ListMonitorsRequest{PageSize: 2, PageToken: token})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range page.GetMonitors() {
			all = append(all, m.GetId())
		}
		token = page.GetNextPageToken()
	}
	if len(all) != 5 || token != "" || !(all[0] < all[1] && all[3] < all[4]) {
		t.Fatalf("got %v, and the token %q, want all five, oldest first, and no token", all, token)
	}
	// Another tenant's pages are empty.
	globex := as(t, h)
	page, err := h.ListMonitors(globex, &monitorv1.ListMonitorsRequest{})
	if err != nil || len(page.GetMonitors()) != 0 {
		t.Fatalf("Globex got %v, %v", page, err)
	}
}
