package identity

import (
	"context"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// asStaff is a context with a member of Pulse's staff calling, the way
// admin's token says it: no tenant, and their name.
func asStaff(t *testing.T) context.Context {
	lin := authn.Claims{Subject: authn.StaffSubject + "lin", Name: "Lin Zhou", Staff: true}
	return authn.With(t.Context(), lin)
}

// billingSays hands identity billing's word on org, the way the consumer does.
func billingSays(t *testing.T, s *PostgresStore, org uuid.UUID, subject string) {
	t.Helper()
	e := events.Event{ID: uuid.NewV7(), Tenant: org, Type: subject, Time: time.Now()}
	ctx := tenant.With(t.Context(), org)
	if err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error { return s.Standing(ctx, tx, e) }); err != nil {
		t.Fatal(err)
	}
}

// stateIs fails unless org is in the state want.
func stateIs(t *testing.T, s *PostgresStore, org uuid.UUID, want State) {
	t.Helper()
	row, err := s.q.GetOrganization(t.Context(), org)
	if err != nil || State(row.State) != want {
		t.Fatalf("got %s, %v, want %s", row.State, err, want)
	}
}

// Staff suspend an organization for abuse. It pays an old invoice, billing
// says it's paid, and the organization stays suspended: billing can only
// lift what billing placed.
func TestPaymentLeavesAbuseHold(t *testing.T) {
	h, _ := newAuth(t)
	_, ada := signUp(t, h, "ada")
	org, _ := uuid.Parse(ada.GetOrganizationId())
	if err := h.store.PutOn(asStaff(t), org, Abuse, "ticket 4129", "Lin Zhou", time.Now()); err != nil {
		t.Fatal(err)
	}
	billingSays(t, h.store, org, events.AccountRestored)
	stateIs(t, h.store, org, Suspended)
}

// Each hold is lifted by its owner, and the organization is active again only
// when no hold is left, whichever goes first.
func TestActiveOnlyWhenNoHoldIsLeft(t *testing.T) {
	h, _ := newAuth(t)
	_, ada := signUp(t, h, "ada")
	org, _ := uuid.Parse(ada.GetOrganizationId())
	staff := NewStaffHandler(h.store)
	id := org.String()

	billingSays(t, h.store, org, events.AccountSuspended)
	stateIs(t, h.store, org, Suspended)
	hold := &identityv1.PlaceHoldRequest{OrganizationId: id, Kind: "abuse", Reason: "ticket 4129"}
	if _, err := staff.PlaceHold(asStaff(t), hold); err != nil {
		t.Fatal(err)
	}
	billingSays(t, h.store, org, events.AccountRestored)
	stateIs(t, h.store, org, Suspended)
	// Staff can't lift billing's hold, or place the customer's, or hold without a reason.
	for _, kind := range []string{"unpaid", "requested"} {
		lift := &identityv1.LiftHoldRequest{OrganizationId: id, Kind: kind, Reason: "x"}
		_, err := staff.LiftHold(asStaff(t), lift)
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("lifting %s: got %v, want permission denied", kind, err)
		}
	}
	_, err := staff.PlaceHold(asStaff(t), &identityv1.PlaceHoldRequest{OrganizationId: id, Kind: "legal"})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a hold with no reason: got %v, want invalid argument", err)
	}
	lift := &identityv1.LiftHoldRequest{OrganizationId: id, Kind: "abuse", Reason: "ticket 4129: stopped"}
	res, err := staff.LiftHold(asStaff(t), lift)
	after := res.GetOrganization()
	if err != nil || after.GetState() != string(Active) || len(after.GetHolds()) > 0 {
		t.Fatalf("got %v, %v, want it active, with no holds", res, err)
	}
}

// Search finds an organization by its owner's address, its slug, its ID or
// part of its name, across tenants, and nothing that doesn't match.
func TestFindOrganizations(t *testing.T) {
	h, _ := newAuth(t)
	req, ada := signUp(t, h, "ada")
	signUp(t, h, "grace")
	staff := NewStaffHandler(h.store)
	for _, q := range []string{req.GetEmail(), req.GetOrganizationSlug(), ada.GetOrganizationId()} {
		res, err := staff.FindOrganizations(asStaff(t), &identityv1.FindOrganizationsRequest{Query: q})
		found := res.GetOrganizations()
		if err != nil || len(found) != 1 || found[0].GetId() != ada.GetOrganizationId() ||
			found[0].GetOwner() != req.GetEmail() {
			t.Fatalf("%s: got %v, %v, want Ada's organization and nothing else", q, found, err)
		}
	}
	// Part of an address finds nobody: an address matches whole, or not at all.
	part := &identityv1.FindOrganizationsRequest{Query: "@acme.test"}
	res, err := staff.FindOrganizations(asStaff(t), part)
	if err != nil || len(res.GetOrganizations()) > 0 {
		t.Fatalf("got %v, %v, want nothing", res.GetOrganizations(), err)
	}
	_, err = staff.FindOrganizations(asStaff(t), &identityv1.FindOrganizationsRequest{Query: "a"})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("one letter: got %v, want invalid argument", err)
	}
}

// Starting an access needs a reason. It's in the organization's trail, with
// the member of staff as the actor, and announced for its owners to hear.
func TestAccessIsRecordedAndAnnounced(t *testing.T) {
	h, _ := newAuth(t)
	_, ada := signUp(t, h, "ada")
	staff := NewStaffHandler(h.store)
	start := &identityv1.StartAccessRequest{
		OrganizationId: ada.GetOrganizationId(), AccessId: uuid.NewV7().String(),
		Until: timestamppb.New(time.Now().Add(time.Minute)), Permissions: []string{"monitors:read"},
	}
	if _, err := staff.StartAccess(asStaff(t), start); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("no reason: got %v, want invalid argument", err)
	}
	start.Reason = "ticket 4127: why did the checkout stop"
	if _, err := staff.StartAccess(asStaff(t), start); err != nil {
		t.Fatal(err)
	}
	var entry auditv1.Recorded
	var payload []byte
	const last = "SELECT payload FROM outbox WHERE tenant_id = $1 AND type = $2 ORDER BY id DESC LIMIT 1"
	org := ada.GetOrganizationId()
	err := h.store.db.QueryRow(t.Context(), last, org, events.IdentityAudit).Scan(&payload)
	if err != nil || proto.Unmarshal(payload, &entry) != nil {
		t.Fatal(err)
	}
	if entry.GetAction() != "access.started" || entry.GetActor().GetKind() != "staff" ||
		entry.GetActor().GetName() != "Lin Zhou" {
		t.Fatalf("got %v, want access.started by staff, Lin Zhou", &entry)
	}
	var n int
	const count = "SELECT count(*) FROM outbox WHERE tenant_id = $1 AND type = $2"
	err = h.store.db.QueryRow(t.Context(), count, org, events.AccessStarted).Scan(&n)
	if err != nil || n != 1 {
		t.Fatalf("got %d, %v, want the access announced once", n, err)
	}
}
