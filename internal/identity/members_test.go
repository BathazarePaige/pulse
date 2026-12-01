package identity

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/identity/migrations"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/tenant/tenanttest"
)

// newOrg stores an organization with a slug nobody else has, and returns its ID.
func newOrg(t *testing.T, store *PostgresStore, name string) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	org := Organization{ID: id, Name: name, Slug: "test-" + id.String(), CreatedAt: time.Now().UTC()}
	if err := store.Create(t.Context(), org); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.db.Exec(context.Background(), "DELETE FROM organizations WHERE id = $1", id)
	})
	return id
}

// Tenant a tries every way to reach tenant b's members, in SQL, as the role the service uses.
func TestMembersDoNotLeak(t *testing.T) {
	db := pgtest.Open(t, "identity", migrations.FS)
	store := NewPostgresStore(db)
	acme, globex := newOrg(t, store, "Acme Inc"), newOrg(t, store, "Globex")

	const insert = `INSERT INTO members (tenant_id, email, role)
		VALUES ($1, 'ada@acme.test', 'owner') RETURNING id`
	tenanttest.NoLeak(t, db, "members", insert, acme, globex)
}

// The same wall, through the store: the code the handlers really call.
func TestMemberStore(t *testing.T) {
	db := pgtest.Open(t, "identity", migrations.FS)
	store := NewPostgresStore(db)
	acme, globex := newOrg(t, store, "Acme Inc"), newOrg(t, store, "Globex")
	asAcme, asGlobex := tenant.With(t.Context(), acme), tenant.With(t.Context(), globex)

	if _, err := store.AddMember(asAcme, "ada@acme.test", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMember(asGlobex, "hank@globex.test", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMember(asAcme, "ada@acme.test", "admin"); !errors.Is(err, ErrMemberExists) {
		t.Fatalf("the same email twice in one organization: got %v, want ErrMemberExists", err)
	}
	if _, err := store.AddMember(asGlobex, "ada@acme.test", "member"); err != nil {
		t.Fatalf("the same email in another organization is fine, got %v", err)
	}

	members, err := store.ListMembers(asAcme)
	if err != nil || len(members) != 1 || members[0].Email != "ada@acme.test" {
		t.Fatalf("Acme should see only Ada, got %v, %v", members, err)
	}
	if _, err := store.ListMembers(t.Context()); !errors.Is(err, tenant.ErrNoTenant) {
		t.Fatalf("with no tenant: got %v, want ErrNoTenant", err)
	}
	_, err = store.AddMember(t.Context(), "eve@acme.test", "owner")
	if !errors.Is(err, tenant.ErrNoTenant) {
		t.Fatalf("with no tenant: got %v, want ErrNoTenant", err)
	}
}

// A token that's valid but carries no tenant can't touch a tenant's data.
func TestMembersNeedATenant(t *testing.T) {
	h := NewMemberHandler(NewPostgresStore(nil)) // no database: the call must stop before it needs one
	_, err := h.ListMembers(t.Context(), &identityv1.ListMembersRequest{})
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("got %v, want permission_denied", err)
	}
}
