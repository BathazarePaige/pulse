package identity

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/golang-jwt/jwt/v5"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// idp is an identity provider that lives in the test: a discovery document, the
// keys it signs with, and a token endpoint, that h is allowed to reach. What's in the next ID token, and
// which key signs it, is up to the test.
type idp struct {
	issuer   string
	key      ed25519.PrivateKey // the key it publishes
	signer   ed25519.PrivateKey // the key the next ID token is signed with
	claims   jwt.MapClaims      // the next ID token
	verifier string             // the PKCE verifier that came with the last code
}

func newIDP(t *testing.T, h *AuthHandler) *idp {
	t.Helper()
	p := &idp{key: authn.NewKey()}
	pub := p.key.Public().(ed25519.PublicKey)
	answer := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		answer(w, map[string]any{
			"issuer": p.issuer, "authorization_endpoint": p.issuer + "/auth",
			"token_endpoint": p.issuer + "/token", "jwks_uri": p.issuer + "/keys",
			"id_token_signing_alg_values_supported": []string{"EdDSA"},
		})
	})
	// The gateway's key set is a JWKS document already, so the provider borrows it.
	mux.Handle("GET /keys", authn.Keys{authn.KeyID(pub): pub})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		p.verifier = r.PostFormValue("code_verifier")
		token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, p.claims)
		token.Header["kid"] = authn.KeyID(pub)
		signed, _ := token.SignedString(p.signer)
		answer(w, map[string]string{"access_token": "unused", "token_type": "Bearer", "id_token": signed})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	// It's on this laptop, so the handler's guard lets its one address through.
	h.idps = newProviders(egress.New(netip.MustParseAddrPort(srv.Listener.Addr().String())))
	// The same server, by the name that a connection on a laptop may use.
	p.issuer = strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	return p
}

// connect gives the session's organization a connection to the provider, the
// way an owner does: through the handler.
func (p *idp) connect(t *testing.T, tm team, owner *identityv1.Session, enforced bool) {
	t.Helper()
	sso := NewSSOHandler(tm.auth, true, everything{})
	_, err := sso.SetConnection(tm.as(t, owner), &identityv1.SetConnectionRequest{
		Connection: &identityv1.Connection{
			Issuer: p.issuer, ClientId: "pulse", DefaultRole: authz.Member, Enforced: enforced,
		},
		ClientSecret: "a-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
}

// login plays a browser through single sign-on: it starts at slug, and comes
// back with a code. The ID token says subject and email, with the nonce we
// sent, unless change edits the provider first.
func (p *idp) login(
	t *testing.T, h *AuthHandler, slug, subject, email string, change func(p *idp),
) (*identityv1.Session, error) {
	t.Helper()
	start, err := h.StartSSO(t.Context(), &identityv1.StartSSORequest{OrganizationSlug: slug})
	if err != nil {
		return nil, err
	}
	sent, err := url.Parse(start.GetRedirectUrl())
	if err != nil || !strings.HasPrefix(start.GetRedirectUrl(), p.issuer+"/auth?") {
		t.Fatalf("the browser is sent to %s", start.GetRedirectUrl())
	}
	query := sent.Query()
	if query.Get("state") != start.GetState() || query.Get("code_challenge_method") != "S256" {
		t.Fatalf("the address has no state, or no PKCE challenge: %s", sent)
	}
	p.signer = p.key
	p.claims = jwt.MapClaims{
		"iss": p.issuer, "aud": "pulse", "sub": subject, "email": email, "email_verified": true,
		"nonce": query.Get("nonce"), "exp": time.Now().Add(time.Minute).Unix(),
	}
	if change != nil {
		change(p)
	}
	finish := &identityv1.FinishSSORequest{State: start.GetState(), Code: "a-code"}
	res, err := h.FinishSSO(t.Context(), finish)
	// PKCE: the verifier we sent with the code is the one behind the challenge.
	sum := sha256.Sum256([]byte(p.verifier))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != query.Get("code_challenge") {
		t.Fatal("the code went to the provider without the verifier that matches the challenge")
	}
	// And a state works once, whatever came of it.
	if _, again := h.FinishSSO(t.Context(), finish); connect.CodeOf(again) != connect.CodeUnauthenticated {
		t.Fatalf("the same state a second time: got %v, want unauthenticated", again)
	}
	return res.GetSession(), err
}

// Everything in an ID token is checked before we believe the email in it.
func TestSSOChecksTheIDToken(t *testing.T) {
	tm := newTeam(t)
	req, ada := signUp(t, tm.auth, "ada")
	p := newIDP(t, tm.auth)
	p.connect(t, tm, ada, false)
	slug, grace := req.GetOrganizationSlug(), address("grace")

	tests := []struct {
		name   string
		change func(p *idp)
	}{
		{"signed with a key the provider doesn't publish", func(p *idp) { p.signer = authn.NewKey() }},
		{"from another issuer", func(p *idp) { p.claims["iss"] = "https://idp.evil.test" }},
		{"for another application", func(p *idp) { p.claims["aud"] = "another-app" }},
		{"for another login: the nonce isn't ours", func(p *idp) { p.claims["nonce"] = "somebody-elses" }},
		{"expired", func(p *idp) { p.claims["exp"] = time.Now().Add(-time.Minute).Unix() }},
		{"an email nobody verified", func(p *idp) { p.claims["email_verified"] = false }},
		{"no email at all", func(p *idp) { delete(p.claims, "email") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := p.login(t, tm.auth, slug, "grace-at-the-provider", grace, tt.change)
			refused(t, tt.name, err, connect.CodeUnauthenticated)
			if _, err := tm.auth.store.UserByEmail(t.Context(), grace); !errors.Is(err, ErrNoUser) {
				t.Fatalf("a login that was refused left a user behind (err: %v)", err)
			}
		})
	}
	// The same login, with nothing wrong.
	if _, err := p.login(t, tm.auth, slug, "grace-at-the-provider", grace, nil); err != nil {
		t.Fatal(err)
	}
	cleanUp(t, tm, grace)
}

// cleanUp deletes the user that single sign-on made for an address.
func cleanUp(t *testing.T, tm team, email string) {
	t.Cleanup(func() {
		const gone = "DELETE FROM users WHERE email = $1"
		_, _ = tm.auth.store.db.Exec(context.Background(), gone, email)
	})
}

// Somebody the provider lets in for the first time gets an account and a seat.
// After that, the subject is who they are.
func TestSSOLogin(t *testing.T) {
	tm := newTeam(t)
	req, ada := signUp(t, tm.auth, "ada")
	hankReq, hank := signUp(t, tm.auth, "hank") // another organization, with no connection
	slug := req.GetOrganizationSlug()
	p := newIDP(t, tm.auth)

	_, err := p.login(t, tm.auth, slug, "grace-1", address("grace"), nil)
	refused(t, "an organization with no connection", err, connect.CodeNotFound)
	_, err = p.login(t, tm.auth, "no-such-organization", "grace-1", address("grace"), nil)
	refused(t, "an organization we don't have", err, connect.CodeNotFound)

	p.connect(t, tm, ada, false)
	grace := address("grace")
	cleanUp(t, tm, grace)
	session, err := p.login(t, tm.auth, slug, "grace-1", strings.ToUpper(grace), nil)
	if err != nil {
		t.Fatal(err)
	}
	found, err := tm.auth.store.Session(t.Context(), hashToken(session.GetToken()))
	if err != nil || found.Email != grace || found.VerifiedAt == nil || found.Role != authz.Member ||
		found.OrganizationID.String() != ada.GetOrganizationId() {
		t.Fatalf("got %+v, %v, want Grace, verified, a member of Ada's organization", found, err)
	}
	// She has no password, so no password is hers.
	_, err = tm.auth.LogIn(t.Context(), &identityv1.LogInRequest{
		Email: grace, Password: "", OrganizationSlug: slug,
	})
	if err != errBadLogin {
		t.Fatalf("a login with no password: got %v", err)
	}

	// She marries, and her address changes. The subject doesn't: same user, same seat.
	renamed, err := p.login(t, tm.auth, slug, "grace-1", address("grace-hopper"), nil)
	if err != nil || renamed.GetUserId() != session.GetUserId() {
		t.Fatalf("got user %s, %v, want %s", renamed.GetUserId(), err, session.GetUserId())
	}
	members, _ := tm.members.ListMembers(tm.as(t, ada), &identityv1.ListMembersRequest{})
	if len(members.GetMembers()) != 2 {
		t.Fatalf("the organization has %d members, want Ada and Grace", len(members.GetMembers()))
	}

	// Ada has had an account here all along. The provider's Ada is the same user.
	linked, err := p.login(t, tm.auth, slug, "ada-1", req.GetEmail(), nil)
	if err != nil || linked.GetUserId() != ada.GetUserId() {
		t.Fatalf("got user %s, %v, want Ada's own", linked.GetUserId(), err)
	}
	// Hank has an account too, in another organization. This provider doesn't speak for him.
	_, err = p.login(t, tm.auth, slug, "hank-1", hankReq.GetEmail(), nil)
	refused(t, "an account from somewhere else", err, connect.CodeAlreadyExists)
	if _, err := tm.auth.store.MemberOf(t.Context(), userID(t, hank), slug); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Hank is a member of Ada's organization now (err: %v)", err)
	}

	// Ada takes Grace off the team. The provider still lets her in, so she's back,
	// with the default role. Whoever should stay out is removed at the provider.
	remove := &identityv1.RemoveMemberRequest{MemberId: members.GetMembers()[1].GetId()}
	if _, err := tm.members.RemoveMember(tm.as(t, ada), remove); err != nil {
		t.Fatal(err)
	}
	if _, err := p.login(t, tm.auth, slug, "grace-1", grace, nil); err != nil {
		t.Fatalf("back in, after being removed: %v", err)
	}
}

func userID(t *testing.T, session *identityv1.Session) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(session.GetUserId())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// An organization that requires single sign-on doesn't take passwords, except
// from its owners.
func TestSSOEnforced(t *testing.T) {
	tm := newTeam(t)
	req, ada := signUp(t, tm.auth, "ada")
	slug := req.GetOrganizationSlug()
	p := newIDP(t, tm.auth)
	p.connect(t, tm, ada, false)
	grace := address("grace")
	cleanUp(t, tm, grace)
	session, err := p.login(t, tm.auth, slug, "grace-1", grace, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Grace gets herself a password, the way a reset link would give her one.
	hash, _ := tm.auth.hasher.Hash(t.Context(), "grace-has-a-password")
	if err := tm.auth.store.SetPasswordHash(t.Context(), userID(t, session), hash); err != nil {
		t.Fatal(err)
	}
	login := func(email, password string) error {
		_, err := tm.auth.LogIn(t.Context(), &identityv1.LogInRequest{
			Email: email, Password: password, OrganizationSlug: slug,
		})
		return err
	}
	if err := login(grace, "grace-has-a-password"); err != nil {
		t.Fatalf("before it's required, a password is a way in: %v", err)
	}
	heidi := tm.invite(t, ada, address("heidi"), authz.Member)
	// She turns two-factor on as well, and leaves a login waiting for its code.
	now := time.Now()
	tm.auth.now = func() time.Time { return now }
	enrolled, err := tm.auth.EnrollTOTP(me(t, session), &identityv1.EnrollTOTPRequest{})
	if err != nil {
		t.Fatal(err)
	}
	first := &identityv1.ConfirmTOTPRequest{Code: codeAt(t, enrolled.GetSecret(), now)}
	if _, err := tm.auth.ConfirmTOTP(me(t, session), first); err != nil {
		t.Fatal(err)
	}
	waiting, err := tm.auth.LogIn(t.Context(), &identityv1.LogInRequest{
		Email: grace, Password: "grace-has-a-password", OrganizationSlug: slug,
	})
	if err != nil || waiting.GetPendingToken() == "" {
		t.Fatalf("got %v, %v, want a pending token", waiting, err)
	}

	p.connect(t, tm, ada, true)
	// Everybody but the owners is logged out.
	lookup := func(s *identityv1.Session) error {
		_, err := tm.auth.store.Session(t.Context(), hashToken(s.GetToken()))
		return err
	}
	if err := lookup(session); !errors.Is(err, ErrNoSession) {
		t.Fatalf("Grace's session from before: %v", err)
	}
	if err := lookup(ada); err != nil {
		t.Fatalf("the owner's session: %v", err)
	}
	refused(t, "a member's password", login(grace, "grace-has-a-password"), connect.CodePermissionDenied)
	// The login that was waiting doesn't get in through the back either.
	now = now.Add(30 * time.Second)
	_, err = tm.auth.FinishLogIn(t.Context(), &identityv1.FinishLogInRequest{
		PendingToken: waiting.GetPendingToken(), Code: codeAt(t, enrolled.GetSecret(), now),
	})
	refused(t, "a login that was waiting for its code", err, connect.CodePermissionDenied)
	// A wrong password learns nothing about the organization.
	if err := login(grace, "not-her-password"); err != errBadLogin {
		t.Fatalf("a wrong password: got %v", err)
	}
	// The owner keeps hers: the way back in, on the day the provider is down.
	if err := login(req.GetEmail(), req.GetPassword()); err != nil {
		t.Fatalf("the owner's password: %v", err)
	}
	// An invitation can't bring in a new password either, and it isn't used up.
	heidi.Password = "horse-battery-staple"
	_, err = tm.auth.AcceptInvitation(t.Context(), heidi)
	refused(t, "an invitation, with a password", err, connect.CodePermissionDenied)
	invited, _ := tm.members.ListInvitations(tm.as(t, ada), &identityv1.ListInvitationsRequest{})
	if len(invited.GetInvitations()) != 1 {
		t.Fatalf("%d invitations are waiting, want Heidi's", len(invited.GetInvitations()))
	}
	// Through the provider, Grace still gets in.
	if _, err := p.login(t, tm.auth, slug, "grace-1", grace, nil); err != nil {
		t.Fatal(err)
	}
}

// What an owner types is checked before it's stored.
func TestSetConnection(t *testing.T) {
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	p := newIDP(t, tm.auth)
	sso := NewSSOHandler(tm.auth, false, everything{}) // as in production: no plain HTTP
	set := func(issuer, role, secret string) error {
		_, err := sso.SetConnection(tm.as(t, ada), &identityv1.SetConnectionRequest{
			Connection:   &identityv1.Connection{Issuer: issuer, ClientId: "pulse", DefaultRole: role},
			ClientSecret: secret,
		})
		return err
	}
	const idp = "https://idp.acme.test"
	refused(t, "plain HTTP", set(p.issuer, authz.Member, "a-secret"), connect.CodeInvalidArgument)
	refused(t, "no secret", set(idp, authz.Member, ""), connect.CodeInvalidArgument)
	refused(t, "a role nobody made", set(idp, "intern", "a-secret"), connect.CodeNotFound)
	// The address is fine, and nothing there speaks OpenID Connect.
	err := set("https://localhost:1", authz.Member, "a-secret")
	refused(t, "an issuer that doesn't answer", err, connect.CodeInvalidArgument)

	// With none stored, there's none to read, and none to remove.
	_, err = sso.GetConnection(tm.as(t, ada), &identityv1.GetConnectionRequest{})
	refused(t, "reading a connection that isn't there", err, connect.CodeNotFound)
	_, err = sso.RemoveConnection(tm.as(t, ada), &identityv1.RemoveConnectionRequest{})
	refused(t, "removing a connection that isn't there", err, connect.CodeNotFound)

	p.connect(t, tm, ada, false)
	res, err := sso.GetConnection(tm.as(t, ada), &identityv1.GetConnectionRequest{})
	got := res.GetConnection()
	if err != nil || got.GetIssuer() != p.issuer || got.GetDefaultRole() != authz.Member {
		t.Fatalf("got %v, %v", got, err)
	}
	// And only its own organization can see it.
	org, _ := uuid.Parse(ada.GetOrganizationId())
	if _, err := tm.auth.store.SSO(tenant.With(t.Context(), org)); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.auth.store.SSO(tenant.With(t.Context(), uuid.NewV7())); !errors.Is(err, ErrNoSSO) {
		t.Fatalf("another tenant read the connection (err: %v)", err)
	}
}

// everything is a plan with every feature in it.
type everything struct{}

func (everything) Has(context.Context, string) (bool, error) { return true, nil }

// nothing is a plan with no feature in it.
type nothing struct{}

func (nothing) Has(context.Context, string) (bool, error) { return false, nil }

// A connection is set up only on a plan that has single sign-on, and the
// refusal names the key. One that's set up keeps working on any plan.
func TestSSOComesWithThePlan(t *testing.T) {
	tm := newTeam(t)
	req, ada := signUp(t, tm.auth, "ada")
	p := newIDP(t, tm.auth)
	p.connect(t, tm, ada, false)

	smaller := NewSSOHandler(tm.auth, true, nothing{})
	_, err := smaller.SetConnection(tm.as(t, ada), &identityv1.SetConnectionRequest{
		Connection:   &identityv1.Connection{Issuer: p.issuer, ClientId: "pulse", DefaultRole: authz.Member},
		ClientSecret: "a-secret",
	})
	if key, ok := entitled.Refused(err); !ok || key != entitled.SSO {
		t.Fatalf("a connection on a plan without it: got %v, want a refusal for sso", err)
	}
	slug := req.GetOrganizationSlug()
	if _, err := p.login(t, tm.auth, slug, "grace-1", address("grace"), nil); err != nil {
		t.Fatalf("a login after the move to a smaller plan: %v", err)
	}
}

// A customer's issuer is an address they typed. One inside our own network,
// like a cloud's metadata service, is refused before anything is sent to it.
func TestIssuerBehindTheGuard(t *testing.T) {
	asked := false
	inside := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		asked = true
	}))
	defer inside.Close()
	h, _ := newAuth(t)
	_, err := h.idps.get(t.Context(), inside.URL)
	if refusal := new(egress.Refusal); !errors.As(err, &refusal) || asked {
		t.Fatalf("an issuer inside our network was asked: %v (%v)", asked, err)
	}
}
