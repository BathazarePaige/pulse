package monitor

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// recorded is every audit entry a tenant's outbox holds, oldest first.
func recorded(t *testing.T, h *Handler, ctx context.Context) []*auditv1.Recorded {
	t.Helper()
	org, _ := tenant.From(ctx)
	const entries = "SELECT payload FROM outbox WHERE tenant_id = $1 AND type = $2 ORDER BY id"
	rows, _ := h.store.db.Query(t.Context(), entries, org, events.MonitorAudit)
	payloads, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		t.Fatal(err)
	}
	var out []*auditv1.Recorded
	for _, p := range payloads {
		var r auditv1.Recorded
		if err := proto.Unmarshal(p, &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, &r)
	}
	return out
}

func actions(rs []*auditv1.Recorded) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.GetAction())
	}
	return out
}

// An entry is there when its change commits, and never when it doesn't. It
// names the monitor, the key that did it, the request, and where it came from.
func TestAuditEntryCommitsWithTheChange(t *testing.T) {
	h := newHandler(t)
	org, _ := tenant.From(as(t, h))
	deploy := authn.With(tenant.With(t.Context(), org), authn.Claims{
		Tenant: org, Subject: "key:pulse_deployscript", Name: "deploy script",
	})
	from := rpc.Origin{Address: "127.0.0.1", Client: "curl/8"}
	deploy = rpc.WithOrigin(rpc.WithRequestID(deploy, "REQ1"), from)
	shop, _ := valid(Settings{Name: "Checkout", URL: "https://shop.acme.test/checkout"})
	m, err := h.store.Create(deploy, shop, plenty)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.Delete(deploy, m.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Delete(deploy, m.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a second delete: got %v", err)
	}
	// A change that fails after its entry was written takes the entry with it.
	boom := errors.New("something after the entry went wrong")
	err = tenant.InTx(deploy, h.store.db, func(tx pgx.Tx) error {
		gone := audit.Target{Kind: "monitor", ID: m.ID.String()}
		if err := audit.Record(deploy, tx, events.MonitorAudit, "monitor.deleted", gone); err != nil {
			return err
		}
		return boom
	})
	got := recorded(t, h, deploy)
	if !errors.Is(err, boom) || !slices.Equal(actions(got), []string{"monitor.created", "monitor.deleted"}) {
		t.Fatalf("got %v and %v, want one entry per change that committed", err, actions(got))
	}
	want := &auditv1.Recorded{
		Action:    "monitor.deleted",
		Actor:     &auditv1.Party{Kind: "key", Id: "pulse_deployscript", Name: "deploy script"},
		Target:    &auditv1.Party{Kind: "monitor", Id: m.ID.String(), Name: "Checkout"},
		Changes:   []*auditv1.Change{{Field: "url", Before: "https://shop.acme.test/checkout"}},
		RequestId: "REQ1", Address: "127.0.0.1", Client: "curl/8",
	}
	if !proto.Equal(got[1], want) {
		t.Fatalf("got %v, want %v", got[1], want)
	}
}

// A change says which settings changed, before and after, and nothing else.
func TestAuditChangeSaysWhatChanged(t *testing.T) {
	h := newHandler(t)
	acme := as(t, h)
	shop, _ := valid(Settings{Name: "Checkout", URL: "https://shop.acme.test/checkout"})
	m, err := h.store.Create(acme, shop, plenty)
	if err != nil {
		t.Fatal(err)
	}
	slower := shop
	slower.Interval = 5 * shop.Interval
	if _, err := h.store.Update(acme, m.ID, slower); err != nil {
		t.Fatal(err)
	}
	got := recorded(t, h, acme)[1]
	want := []*auditv1.Change{{Field: "interval", Before: "1m0s", After: "5m0s"}}
	changes := got.GetChanges()
	if got.GetAction() != "monitor.changed" || len(changes) != 1 || !proto.Equal(changes[0], want[0]) {
		t.Fatalf("got %v", got)
	}
}
