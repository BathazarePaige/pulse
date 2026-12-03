package identity

import (
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/dev-marker/pulse/internal/identity/migrations"
	"github.com/dev-marker/pulse/internal/platform/crypt/crypttest"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// What an organization leaves in identity: an owner who's only here, a
// custom role, an invitation, single sign-on with a person who came through
// it, an API key, a session, its moves, a start that's due, an event, and a
// copy it asked for.
var seed = []string{
	`INSERT INTO organizations (id, name, slug, created_at, state)
		VALUES ($1::uuid, 'Org', $1::uuid::text, now(), 'expired')`,
	`INSERT INTO users (id, email, password_hash) VALUES (uuidv7(), 'owner@' || $1::uuid::text, '')`,
	`INSERT INTO members (tenant_id, user_id, email, role)
		SELECT $1, id, email, 'owner' FROM users WHERE email = 'owner@' || $1::uuid::text`,
	`INSERT INTO roles (id, tenant_id, name, permissions) VALUES (uuidv7(), $1, 'auditor', '{audit:read}')`,
	`INSERT INTO invitations (tenant_id, email, role, token_hash, invited_by, expires_at)
		SELECT $1, 'new@' || $1::uuid::text, 'member', uuidv7()::text::bytea, user_id,
			now() + interval '1 day'
		FROM members WHERE tenant_id = $1`,
	`INSERT INTO sso_connections (tenant_id, issuer, client_id, client_secret_sealed, default_role)
		VALUES ($1, 'http://localhost:5556/dex', 'pulse', 's1:1:c2VhbGVk', 'member')`,
	`INSERT INTO sso_identities (tenant_id, issuer, subject, user_id)
		SELECT $1, 'http://localhost:5556/dex', 'sub-1', user_id FROM members WHERE tenant_id = $1`,
	`INSERT INTO api_key_prefixes (prefix, tenant_id)
		VALUES ('pulse_' || left(md5($1::uuid::text), 12), $1)`,
	`INSERT INTO api_keys (tenant_id, name, prefix, secret_hash, scopes, created_by)
		SELECT $1, 'deploy script', prefix, '\x00', '{monitors:read}',
			(SELECT user_id FROM members WHERE tenant_id = $1)
		FROM api_key_prefixes WHERE tenant_id = $1`,
	`INSERT INTO sessions (token_hash, user_id, organization_id, expires_at)
		SELECT uuidv7()::text::bytea, user_id, $1, now() + interval '1 day'
		FROM members WHERE tenant_id = $1`,
	`INSERT INTO organization_moves (tenant_id, from_state, to_state, reason)
		VALUES ($1, 'closed', 'expired', 'its grace period ended')`,
	`INSERT INTO workflow_starts (organization_id, workflow) VALUES ($1, 'erasure')`,
	`INSERT INTO outbox (tenant_id, type, payload, published_at) VALUES ($1, 'test', '\x00', now())`,
	`INSERT INTO exports (tenant_id, requested_by, email, status, file)
		SELECT $1, user_id, email, 'ready', 'exports/' || $1::uuid::text || '/copy.zip'
		FROM members WHERE tenant_id = $1`,
}

// Every table is erased but the report. Acme's owner goes for good, and a
// consultant who's in Globex too keeps her account, and Globex.
func TestEveryTenantTableIsErased(t *testing.T) {
	db := pgtest.Open(t, "identity", migrations.FS)
	erasuretest.Covers(t, db, erasing)
	acme, globex := uuid.NewV7(), uuid.NewV7()
	erasuretest.Seed(t, db, acme, seed...)
	erasuretest.Seed(t, db, globex, seed...)
	consultant := uuid.NewV7()
	if _, err := db.Exec(t.Context(), "INSERT INTO users (id, email, password_hash) VALUES ($1, $2, '')",
		consultant, consultant.String()+"@consulting.test"); err != nil {
		t.Fatal(err)
	}
	for _, org := range []uuid.UUID{acme, globex} {
		erasuretest.Seed(t, db, org, `INSERT INTO members (tenant_id, user_id, email, role)
			VALUES ($1, '`+consultant.String()+`', 'grace@consulting.test', 'admin')`)
	}
	before := erasuretest.Count(t, db, globex)
	store, err := files.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, org := range []uuid.UUID{acme, globex} {
		copy := "exports/" + org.String() + "/copy.zip"
		if _, err := store.Write(t.Context(), copy, strings.NewReader("a copy")); err != nil {
			t.Fatal(err)
		}
	}
	steps := NewSteps(NewPostgresStore(db, crypttest.Keys(t, "identity")), store, Links{})
	var report []tenancy.Removed
	for range 2 {
		r, err := steps.Erase(t.Context(), acme)
		if err != nil {
			t.Fatal(err)
		}
		report = append(report, r)
	}
	erasuretest.Erased(t, db, erasing, acme, globex, before)
	if report[0].Rows["users"] != 1 {
		t.Errorf("deleted %d accounts, not Acme's owner alone", report[0].Rows["users"])
	}
	left, _ := store.List(t.Context(), "exports/")
	kept := []string{"exports/" + globex.String() + "/copy.zip"}
	if report[0].Rows["export files"] != 1 || !slices.Equal(left, kept) {
		t.Errorf("deleted %d copies, and these are left: %v", report[0].Rows["export files"], left)
	}
	var people int
	query := "SELECT count(*) FROM users WHERE id = $1 OR email = 'owner@' || $2::text"
	if err := db.QueryRow(t.Context(), query, consultant, globex).Scan(&people); err != nil || people != 2 {
		t.Errorf("the consultant and Globex's owner: %d accounts, %v", people, err)
	}
	if err := steps.Erased(t.Context(), acme, report); err != nil {
		t.Fatal(err)
	}
	var state, slug string
	row := db.QueryRow(t.Context(), "SELECT state, slug FROM organizations WHERE id = $1", acme)
	if err := row.Scan(&state, &slug); err != nil || state != "erased" || slug != acme.String() {
		t.Errorf("the tombstone is %s, %s, %v", state, slug, err)
	}
}
