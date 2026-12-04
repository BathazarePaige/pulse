package audit

import (
	"log/slog"
	"testing"
	"uuid"

	"connectrpc.com/connect"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/rpc/rpctest"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/tenant/tenanttest"
	"github.com/jackc/pgx/v5"
)

// Every call needs a token, but the public keys.
func TestEveryCallNeedsAToken(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	srv := server.New(log)
	opts := rpc.HandlerOptions(log, authn.NewVerifier(authn.Keys{}))
	Mount(srv, NewHandler(nil), opts)
	MountStaff(srv, NewStaff(nil), opts)
	rpctest.RequireToken(t, srv, "pulse.audit.v1", "/pulse.audit.v1.AuditService/ListSigningKeys")
}

// Owners and admins read the trail, members don't, and nobody else does.
func TestPermissionMatrix(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	signer, staff := authn.NewSigner(authn.NewKey()), authn.NewStaffSigner(authn.NewKey())
	srv := server.New(log)
	opts := rpc.HandlerOptions(log, authn.NewVerifier(signer.Keys()).WithStaff(staff.Keys()))
	store := newStore(t)
	Mount(srv, NewHandler(store), opts)
	MountStaff(srv, NewStaff(store), opts)
	rpctest.Matrix(t, srv, signer, "pulse.audit.v1")
	rpctest.StaffMatrix(t, srv, staff, "pulse.audit.v1")
}

// Every tenant table keeps tenants apart, the trail and its checkpoints.
func TestTrailsDoNotLeak(t *testing.T) {
	s := newStore(t)
	a, b := uuid.NewV7(), uuid.NewV7()
	const entry = `INSERT INTO entries (id, tenant_id, seq, occurred_at, action, actor_id,
			actor_name, target_id, body, prev_hash, hash)
		VALUES (uuidv7(), $1, 1, now(), 'monitor.deleted', 'ada', 'ada', 'm', '', '', '') RETURNING id`
	tenanttest.NoLeak(t, s.db, "entries", entry, a, b)
	const checkpoint = `INSERT INTO checkpoints (tenant_id, seq, hash, signed_at, key_id, signature)
		VALUES ($1, 1, '', now(), 'k', '') RETURNING id`
	tenanttest.NoLeak(t, s.db, "checkpoints", checkpoint, a, b)
}

// A security team pages through what one actor did, or one kind of action,
// with a key that holds audit:read. Their first page is in the trail too.
func TestFiltersAndPages(t *testing.T) {
	s := newStore(t)
	h := NewHandler(s)
	ctx := withTrail(t, s, 5)
	consumer := events.NewConsumer(nil, s.db, "audit-test", events.Audit, s.Handle, discard)
	for range 3 {
		if _, err := consumer.Handle(ctx, event(t, tenantOf(ctx), "monitor.deleted", "grace")); err != nil {
			t.Fatal(err)
		}
	}
	key := authn.With(ctx, authn.Claims{
		Tenant: tenantOf(ctx), Subject: "key:pulse_securityteam", Name: "our SIEM",
		Permissions: []string{"audit:read"},
	})
	list := func(req *auditv1.ListEntriesRequest) *auditv1.ListEntriesResponse {
		t.Helper()
		res, err := h.ListEntries(key, req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if got := list(&auditv1.ListEntriesRequest{Actor: "grace"}); len(got.GetEntries()) != 3 {
		t.Fatalf("by actor: got %d entries, want 3", len(got.GetEntries()))
	}
	if got := list(&auditv1.ListEntriesRequest{Action: "monitor.changed.*"}); len(got.GetEntries()) != 5 {
		t.Fatalf("by a prefix: got %d entries, want 5", len(got.GetEntries()))
	}
	// Two at a time, newest first, and every entry once.
	var seqs []int64
	req := &auditv1.ListEntriesRequest{Action: "monitor.*", PageSize: 2}
	for {
		page := list(req)
		for _, e := range page.GetEntries() {
			seqs = append(seqs, e.GetSeq())
		}
		if page.GetNextPageToken() == "" {
			break
		}
		req.PageToken = page.GetNextPageToken()
	}
	if len(seqs) != 8 || seqs[0] != 8 || seqs[7] != 1 {
		t.Fatalf("got %v, want 8 down to 1", seqs)
	}
	// Three searches, three entries for the trail: who read it, and what they asked.
	var n int
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		const read = "SELECT count(*) FROM outbox WHERE tenant_id = $1 AND type = $2"
		return tx.QueryRow(ctx, read, tenantOf(ctx), events.AuditAudit).Scan(&n)
	})
	if err != nil || n != 3 {
		t.Fatalf("got %d searches written down (%v), want 3", n, err)
	}
	_, err = h.ListEntries(key, &auditv1.ListEntriesRequest{PageToken: "nonsense"})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a cursor we never made: got %v", err)
	}
}
