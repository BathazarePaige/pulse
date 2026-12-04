package identity

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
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

// Tenant a tries every way to reach tenant b's rows, in SQL, as the role the
// service uses. Once for every table that has a tenant_id.
func TestTenantTablesDoNotLeak(t *testing.T) {
	h, _ := newAuth(t)
	db, store := h.store.db, h.store
	_, ada := signUp(t, h, "ada")

	tables := map[string]string{
		"members": `INSERT INTO members (tenant_id, email, role)
			VALUES ($1, 'ada@acme.test', 'owner') RETURNING id`,
		"roles": `INSERT INTO roles (tenant_id, name, permissions)
			VALUES ($1, 'support', '{members:read}') RETURNING id`,
		"invitations": fmt.Sprintf(`INSERT INTO invitations
			(tenant_id, email, role, token_hash, invited_by, expires_at)
			VALUES ($1, 'grace@acme.test', 'member', '\x00', '%s', now() + interval '1 day')
			RETURNING id`, ada.GetUserId()),
		"sso_connections": `INSERT INTO sso_connections
			(tenant_id, issuer, client_id, client_secret_sealed, default_role)
			VALUES ($1, 'https://idp.acme.test', 'pulse', 's1:1:c2VhbGVk', 'member') RETURNING id`,
		"sso_identities": fmt.Sprintf(`INSERT INTO sso_identities (tenant_id, issuer, subject, user_id)
			VALUES ($1, 'https://idp.acme.test', 'ada', '%s') RETURNING id`, ada.GetUserId()),
		"api_keys": fmt.Sprintf(`INSERT INTO api_keys
			(tenant_id, name, prefix, secret_hash, scopes, created_by)
			VALUES ($1, 'a key', 'pulse_' || left(md5(random()::text), 12), '\x00', '{monitors:read}',
			'%s') RETURNING id`, ada.GetUserId()),
		"holds": `INSERT INTO holds (tenant_id, kind, reason, placed_by)
			VALUES ($1, 'abuse', 'ticket 4129', 'Lin Zhou') RETURNING id`,
		"organization_moves": `INSERT INTO organization_moves (tenant_id, from_state, to_state, reason)
			VALUES ($1, 'setting_up', 'active', 'set up') RETURNING id`,
		"memberships": fmt.Sprintf(`INSERT INTO memberships (user_id, tenant_id, role)
			VALUES ('%s', $1, 'owner') RETURNING id`, ada.GetUserId()),
		"exports": fmt.Sprintf(`INSERT INTO exports (tenant_id, requested_by, email)
			VALUES ($1, '%s', 'ada@acme.test') RETURNING id`, ada.GetUserId()),
	}
	for table, insert := range tables {
		t.Run(table, func(t *testing.T) {
			acme, globex := newOrg(t, store, "Acme Inc"), newOrg(t, store, "Globex")
			tenanttest.NoLeak(t, db, table, insert, acme, globex)
		})
	}
}

// A token that's valid but carries no tenant can't touch a tenant's data.
func TestMembersNeedATenant(t *testing.T) {
	// No database: the call must stop before it needs one.
	h := NewMemberHandler(NewPostgresStore(nil, nil), nil, slog.New(slog.DiscardHandler), "")
	_, err := h.ListMembers(t.Context(), &identityv1.ListMembersRequest{})
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("got %v, want permission_denied", err)
	}
}

// team is what the member tests work with: both handlers on the real database,
// and the mail they send.
type team struct {
	auth    *AuthHandler
	members *MemberHandler
	roles   *RoleHandler
	mail    *outbox
}

func newTeam(t *testing.T) team {
	t.Helper()
	auth, mail := newAuth(t)
	members := NewMemberHandler(auth.store, mail, slog.New(slog.DiscardHandler), "http://pulse.test")
	return team{auth: auth, members: members, roles: NewRoleHandler(auth.store), mail: mail}
}

// as returns the context a handler gets when the gateway has identified this
// session: its tenant, its user, and the permissions that a lookup finds today.
func (tm team) as(t *testing.T, session *identityv1.Session) context.Context {
	t.Helper()
	found, err := tm.auth.store.Session(t.Context(), hashToken(session.GetToken()))
	if err != nil {
		t.Fatal(err)
	}
	claims := authn.Claims{
		Tenant: found.OrganizationID, Subject: found.UserID.String(), Permissions: found.Permissions,
	}
	return tenant.With(authn.With(t.Context(), claims), claims.Tenant)
}

// The link in an invitation, with the organization it names and its token.
var joinRE = regexp.MustCompile(`http://pulse\.test/join\?org=([a-z0-9-]+)&token=([A-Z2-7]{26})`)

// invite sends an invitation as the session's user, and returns the request
// that accepts it, read out of the email.
func (tm team) invite(
	t *testing.T, session *identityv1.Session, email, role string,
) *identityv1.AcceptInvitationRequest {
	t.Helper()
	before := len(tm.mail.messages(0))
	req := &identityv1.InviteMemberRequest{Email: email, Role: role}
	if _, err := tm.members.InviteMember(tm.as(t, session), req); err != nil {
		t.Fatal(err)
	}
	sent := tm.mail.messages(before + 1)
	link := joinRE.FindStringSubmatch(sent[len(sent)-1])
	if link == nil {
		t.Fatalf("no link in the invitation: %s", sent[len(sent)-1])
	}
	return &identityv1.AcceptInvitationRequest{OrganizationSlug: link[1], Token: link[2]}
}

// join accepts an invitation as somebody with no account, and returns their session.
func (tm team) join(t *testing.T, accept *identityv1.AcceptInvitationRequest) *identityv1.Session {
	t.Helper()
	accept.Password = "horse-battery-staple"
	res, err := tm.auth.AcceptInvitation(t.Context(), accept)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		const gone = "DELETE FROM users WHERE id = $1"
		_, _ = tm.auth.store.db.Exec(context.Background(), gone, res.GetSession().GetUserId())
	})
	return res.GetSession()
}

// refused fails the test unless err carries this code.
func refused(t *testing.T, what string, err error, want connect.Code) {
	t.Helper()
	if err == nil || connect.CodeOf(err) != want {
		t.Fatalf("%s: got %v, want %s", what, err, want)
	}
}

// address returns an email nobody else has, at acme.test.
func address(name string) string {
	return name + "-" + uuid.NewV7().String() + "@acme.test"
}

func TestInvitations(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	grace := address("grace")
	accept := tm.invite(t, ada, grace, authz.Member)

	// It's waiting, and its link is in the email and nowhere else.
	waiting, err := tm.members.ListInvitations(tm.as(t, ada), &identityv1.ListInvitationsRequest{})
	if err != nil || len(waiting.GetInvitations()) != 1 || waiting.GetInvitations()[0].GetEmail() != grace {
		t.Fatalf("got %v, %v, want Grace's invitation", waiting, err)
	}
	// A wrong token, and the right token for the wrong organization.
	_, hank := signUp(t, tm.auth, "hank")
	elsewhere := tm.invite(t, hank, address("heidi"), authz.Member).GetOrganizationSlug()
	for _, bad := range []*identityv1.AcceptInvitationRequest{
		{OrganizationSlug: accept.GetOrganizationSlug(), Token: "NOT" + accept.GetToken()[3:]},
		{OrganizationSlug: elsewhere, Token: accept.GetToken()},
		{OrganizationSlug: "no-such-organization", Token: accept.GetToken()},
	} {
		bad.Password = "horse-battery-staple"
		_, err := tm.auth.AcceptInvitation(t.Context(), bad)
		refused(t, "a link that isn't Grace's", err, connect.CodeNotFound)
	}
	// Somebody who's logged in as another address can't take Grace's seat.
	_, err = tm.auth.AcceptInvitation(tm.as(t, hank), accept)
	refused(t, "Hank, with Grace's link", err, connect.CodePermissionDenied)

	// Grace has no account. She gets one, a seat in Acme, and a session.
	session := tm.join(t, accept)
	found, err := tm.auth.store.Session(t.Context(), hashToken(session.GetToken()))
	if err != nil || found.Role != authz.Member || found.VerifiedAt == nil ||
		found.OrganizationID.String() != ada.GetOrganizationId() || found.Email != grace {
		t.Fatalf("got %+v, %v, want Grace, verified, a member of Acme", found, err)
	}
	// The link worked once. And there's nothing left waiting.
	_, err = tm.auth.AcceptInvitation(t.Context(), accept)
	refused(t, "the same link again", err, connect.CodeNotFound)
	waiting, _ = tm.members.ListInvitations(tm.as(t, ada), &identityv1.ListInvitationsRequest{})
	if len(waiting.GetInvitations()) != 0 {
		t.Fatalf("an accepted invitation is still waiting: %v", waiting)
	}
	// And a member can't be invited a second time.
	again := &identityv1.InviteMemberRequest{Email: grace, Role: authz.Member}
	_, err = tm.members.InviteMember(tm.as(t, ada), again)
	refused(t, "inviting a member", err, connect.CodeAlreadyExists)
}

// Somebody who has an account accepts with their session, and gets a second organization.
func TestInvitationForAnAccount(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	graceReq, grace := signUp(t, tm.auth, "grace") // she has an organization of her own
	accept := tm.invite(t, ada, graceReq.GetEmail(), authz.Admin)

	// Without her session, the link alone isn't enough: that would hand her
	// account to whoever reads her mail.
	slug := accept.GetOrganizationSlug()
	stolen := &identityv1.AcceptInvitationRequest{
		OrganizationSlug: slug, Token: accept.GetToken(), Password: "a-password-of-mine",
	}
	_, err := tm.auth.AcceptInvitation(t.Context(), stolen)
	refused(t, "the link, without her session", err, connect.CodeAlreadyExists)
	res, err := tm.auth.AcceptInvitation(tm.as(t, grace), accept)
	if err != nil || res.GetSession() != nil {
		t.Fatalf("got %v, %v, want no error and no new session", res, err)
	}
	// She's in both now. A login names the one it's for.
	in := &identityv1.LogInRequest{
		Email: graceReq.GetEmail(), Password: graceReq.GetPassword(), OrganizationSlug: slug,
	}
	login, err := tm.auth.LogIn(t.Context(), in)
	if err != nil || login.GetSession().GetOrganizationId() != ada.GetOrganizationId() {
		t.Fatalf("got %v, %v, want a session in Ada's organization", login, err)
	}
	got := mustClaims(t, tm.as(t, login.GetSession()))
	if !slices.Contains(got.Permissions, authz.RolesManage) {
		t.Fatal("Grace was invited as an admin, and can't manage roles")
	}
}

func mustClaims(t *testing.T, ctx context.Context) authn.Claims {
	t.Helper()
	claims, ok := authn.From(ctx)
	if !ok {
		t.Fatal("no claims in the context")
	}
	return claims
}

// An invitation that ran out, one that was replaced, and one that was taken back.
func TestInvitationsEnd(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	asAda := tm.as(t, ada)
	dead := func(what string, accept *identityv1.AcceptInvitationRequest) {
		t.Helper()
		accept.Password = "horse-battery-staple"
		_, err := tm.auth.AcceptInvitation(t.Context(), accept)
		refused(t, what, err, connect.CodeNotFound)
	}

	expired := tm.invite(t, ada, address("grace"), authz.Member)
	err := tenant.InTx(asAda, tm.auth.store.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(asAda, "UPDATE invitations SET expires_at = now() - interval '1 minute'")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	dead("expired", expired)

	// Inviting the same address again replaces the link.
	heidi := address("heidi")
	first := tm.invite(t, ada, heidi, authz.Member)
	second := tm.invite(t, ada, heidi, authz.Admin)
	dead("replaced", first)

	waiting, _ := tm.members.ListInvitations(asAda, &identityv1.ListInvitationsRequest{})
	if len(waiting.GetInvitations()) != 1 || waiting.GetInvitations()[0].GetRole() != authz.Admin {
		t.Fatalf("got %v, want one invitation, for Heidi as an admin", waiting)
	}
	revoke := &identityv1.RevokeInvitationRequest{Id: waiting.GetInvitations()[0].GetId()}
	if _, err := tm.members.RevokeInvitation(asAda, revoke); err != nil {
		t.Fatal(err)
	}
	dead("taken back", second)
	_, err = tm.members.RevokeInvitation(asAda, revoke)
	refused(t, "taking it back twice", err, connect.CodeNotFound)
}

// An organization keeps at least one owner, whoever asks.
func TestLastOwner(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	asAda := tm.as(t, ada)
	grace := tm.join(t, tm.invite(t, ada, address("grace"), authz.Owner))

	list, err := tm.members.ListMembers(asAda, &identityv1.ListMembersRequest{})
	if err != nil || len(list.GetMembers()) != 2 {
		t.Fatalf("got %v, %v, want Ada and Grace", list, err)
	}
	adaID, graceID := list.GetMembers()[0].GetId(), list.GetMembers()[1].GetId()

	// With two owners, one can go. Grace removes Ada, and Ada's session is dead.
	asGrace := tm.as(t, grace)
	remove := &identityv1.RemoveMemberRequest{MemberId: adaID}
	if _, err := tm.members.RemoveMember(asGrace, remove); err != nil {
		t.Fatal(err)
	}
	_, err = tm.auth.LookupSession(t.Context(), &identityv1.LookupSessionRequest{Token: ada.GetToken()})
	refused(t, "Ada's session after she was removed", err, connect.CodeNotFound)
	// Now Grace is the last one. She can't leave, and she can't step down.
	_, err = tm.members.RemoveMember(asGrace, &identityv1.RemoveMemberRequest{MemberId: graceID})
	refused(t, "removing the last owner", err, connect.CodeFailedPrecondition)
	down := &identityv1.ChangeRoleRequest{MemberId: graceID, Role: authz.Admin}
	_, err = tm.members.ChangeRole(asGrace, down)
	refused(t, "demoting the last owner", err, connect.CodeFailedPrecondition)
	// Changing her to the role she has is fine, and so is a member nobody has heard of.
	same := &identityv1.ChangeRoleRequest{MemberId: graceID, Role: authz.Owner}
	if _, err := tm.members.ChangeRole(asGrace, same); err != nil {
		t.Fatal(err)
	}
	remove.MemberId = uuid.NewV7().String()
	_, err = tm.members.RemoveMember(asGrace, remove)
	refused(t, "removing nobody", err, connect.CodeNotFound)
}
