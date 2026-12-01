package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

// A logger that says nothing, and the key these tests' gateway signs with.
var (
	quiet  = slog.New(slog.DiscardHandler)
	signer = authn.NewSigner(authn.NewKey())
)

// fakeAuth stands in for identity's AuthService. It knows one session, Ada's, and
// answers every other call with err. It keeps the context of the last call.
type fakeAuth struct {
	identityv1connect.AuthServiceClient // the calls these tests don't make
	session                             *identityv1.Session
	err                                 error
	loggedOut                           string
	calls                               int
	ctx                                 context.Context
}

func ada(verified bool) *identityv1.Session {
	return &identityv1.Session{
		Token: "adas-token", UserId: uuid.NewV7().String(), Email: "ada@acme.test", Verified: verified,
		OrganizationId: uuid.NewV7().String(), ExpiresAt: timestamppb.New(time.Now().Add(time.Hour)),
		Role: "member", Permissions: []string{authz.MembersRead, authz.MonitorsRead},
	}
}

func (f *fakeAuth) SignUp(
	ctx context.Context, _ *identityv1.SignUpRequest,
) (*identityv1.SignUpResponse, error) {
	f.calls, f.ctx = f.calls+1, ctx
	return &identityv1.SignUpResponse{Session: f.session}, f.err
}

func (f *fakeAuth) LogIn(
	ctx context.Context, _ *identityv1.LogInRequest,
) (*identityv1.LogInResponse, error) {
	f.calls, f.ctx = f.calls+1, ctx
	return &identityv1.LogInResponse{Session: f.session}, f.err
}

func (f *fakeAuth) LogOut(
	_ context.Context, req *identityv1.LogOutRequest,
) (*identityv1.LogOutResponse, error) {
	f.loggedOut = req.GetToken()
	return &identityv1.LogOutResponse{}, f.err
}

func (f *fakeAuth) RequestPasswordReset(
	ctx context.Context, _ *identityv1.RequestPasswordResetRequest,
) (*identityv1.RequestPasswordResetResponse, error) {
	f.calls, f.ctx = f.calls+1, ctx
	return &identityv1.RequestPasswordResetResponse{}, f.err
}

func (f *fakeAuth) ResetPassword(
	ctx context.Context, _ *identityv1.ResetPasswordRequest,
) (*identityv1.ResetPasswordResponse, error) {
	f.calls, f.ctx = f.calls+1, ctx
	return &identityv1.ResetPasswordResponse{}, f.err
}

func (f *fakeAuth) LookupSession(
	_ context.Context, req *identityv1.LookupSessionRequest,
) (*identityv1.LookupSessionResponse, error) {
	if f.session == nil || req.GetToken() != f.session.GetToken() {
		return nil, coded(connect.CodeNotFound, "no such session")
	}
	return &identityv1.LookupSessionResponse{Session: f.session}, nil
}

// AcceptInvitation answers with a new session only for a caller who has none.
func (f *fakeAuth) AcceptInvitation(
	ctx context.Context, _ *identityv1.AcceptInvitationRequest,
) (*identityv1.AcceptInvitationResponse, error) {
	f.calls, f.ctx = f.calls+1, ctx
	res := &identityv1.AcceptInvitationResponse{}
	claims, _ := authn.NewVerifier(signer.Keys()).Verify(ctx, authn.Token(ctx))
	if claims.Subject == anonymous {
		res.Session = f.session
	}
	return res, f.err
}

// fakeMembers stands in for identity's members. It answers every call with err,
// and keeps the context of the last one.
type fakeMembers struct {
	identityv1connect.MemberServiceClient // the calls these tests don't make
	ctx                                   context.Context
	err                                   error
}

func (f *fakeMembers) ListMembers(
	ctx context.Context, _ *identityv1.ListMembersRequest,
) (*identityv1.ListMembersResponse, error) {
	f.ctx = ctx
	return &identityv1.ListMembersResponse{}, f.err
}

func (f *fakeMembers) InviteMember(
	ctx context.Context, _ *identityv1.InviteMemberRequest,
) (*identityv1.InviteMemberResponse, error) {
	f.ctx = ctx
	return &identityv1.InviteMemberResponse{}, f.err
}

func (f *fakeMembers) ChangeRole(
	ctx context.Context, _ *identityv1.ChangeRoleRequest,
) (*identityv1.ChangeRoleResponse, error) {
	f.ctx = ctx
	return &identityv1.ChangeRoleResponse{}, f.err
}

func (f *fakeMembers) RemoveMember(
	ctx context.Context, _ *identityv1.RemoveMemberRequest,
) (*identityv1.RemoveMemberResponse, error) {
	f.ctx = ctx
	return &identityv1.RemoveMemberResponse{}, f.err
}

func coded(code connect.Code, msg string) error {
	return connect.NewError(code, errors.New(msg))
}

// call sends one request to the API, with any headers, and returns the response.
func call(api http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, req)
	return rec
}

func TestStatuses(t *testing.T) {
	const (
		signUp = "POST /v1/signup"
		logIn  = "POST /v1/login"
		forgot = "POST /v1/password-reset"
		reset  = "POST /v1/password-reset/confirm"
	)
	slow := coded(connect.CodeResourceExhausted, "too many attempts")
	slow.(*connect.Error).Meta().Set("Retry-After", "840")
	tests := []struct {
		name   string
		route  string
		err    error // what identity answers
		status int
		want   string // a piece of the response body
	}{
		{"signed up", signUp, nil, 201, `"email":"ada@acme.test"`},
		{"logged in", logIn, nil, 200, `"verified":true`},
		{"a reset link, asked for", forgot, nil, 202, "on its way"},
		{"a new password", reset, nil, 204, ""},
		{"a reset link that's used up", reset, coded(connect.CodeNotFound, "used"), 404, "used"},
		{"invalid", signUp, coded(connect.CodeInvalidArgument, "bad slug"), 400, "bad slug"},
		{"a wrong password", logIn, coded(connect.CodeUnauthenticated, "bad login"), 401, "bad login"},
		{"taken", signUp, coded(connect.CodeAlreadyExists, "slug taken"), 409, "slug taken"},
		{"too many attempts", logIn, slow, 429, "too many attempts"},
		{"identity is down", logIn, coded(connect.CodeUnavailable, "dial 10.0.0.7"), 503, "Unavailable"},
		{"identity is slow", logIn, coded(connect.CodeDeadlineExceeded, "2s"), 504, "Gateway Timeout"},
		{"a bug", logIn, errors.New("nil pointer"), 500, "Internal Server Error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			method, path, _ := strings.Cut(tt.route, " ")
			auth := &fakeAuth{session: ada(true), err: tt.err}
			rec := call(New(quiet, signer, auth, nil, nil, false).Handler(), method, path, `{}`)
			body := rec.Body.String()
			if rec.Code != tt.status || !strings.Contains(body, tt.want) {
				t.Fatalf("got %d %s, want %d with %s", rec.Code, body, tt.status, tt.want)
			}
			if strings.Contains(body, "10.0.0.7") || strings.Contains(body, "nil pointer") {
				t.Fatalf("the body says what went wrong inside: %s", body)
			}
			if wait := rec.Header().Get("Retry-After"); (wait == "840") != (tt.status == 429) {
				t.Fatalf("Retry-After is %q on a %d", wait, tt.status)
			}
			// Before there's a session, identity is called by nobody, for no tenant.
			claims, err := authn.NewVerifier(signer.Keys()).Verify(t.Context(), authn.Token(auth.ctx))
			if err != nil || claims.Subject != anonymous || claims.Tenant != uuid.Nil() {
				t.Fatalf("identity was sent %+v (err: %v), want an anonymous token", claims, err)
			}
		})
	}
}

// A body we don't accept never reaches identity, and the error carries the request's ID.
func TestBadBody(t *testing.T) {
	bodies := []string{``, `{"email":"ada@acme.test"`, `{"email":"ada@acme.test","admin":true}`, `{} {}`}
	for _, body := range bodies {
		auth := &fakeAuth{}
		rec := call(New(quiet, signer, auth, nil, nil, false).Handler(), "POST", "/v1/signup", body)
		var p problem
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusBadRequest || auth.calls != 0 {
			t.Fatalf("body %q: got %d, and %d calls to identity", body, rec.Code, auth.calls)
		}
		if id := rec.Header().Get("X-Request-Id"); id == "" || p.RequestID != id {
			t.Fatalf("body %q: request ID %q in the body, %q in the header", body, p.RequestID, id)
		}
	}
}

// The session goes out in a cookie that scripts can't read, and nowhere else.
func TestSessionCookie(t *testing.T) {
	for _, secure := range []bool{false, true} {
		auth := &fakeAuth{session: ada(true)}
		api := New(quiet, signer, auth, nil, nil, secure).Handler()
		rec := call(api, "POST", "/v1/login", `{"email":"ada@acme.test","password":"x"}`)
		cookies := rec.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("got %d cookies, want 1", len(cookies))
		}
		c := cookies[0]
		if c.Value != "adas-token" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" ||
			c.MaxAge < 3590 || c.MaxAge > 3600 {
			t.Fatalf("the cookie is %+v", c)
		}
		if c.Secure != secure || strings.HasPrefix(c.Name, "__Host-") != secure {
			t.Fatalf("secure is %v, and the cookie is %s, Secure: %v", secure, c.Name, c.Secure)
		}
		if strings.Contains(rec.Body.String(), "adas-token") {
			t.Fatalf("the token is in the body, where a script can read it: %s", rec.Body)
		}

		// Logging out ends the session at identity, and deletes the cookie.
		rec = call(api, "POST", "/v1/logout", "", "Cookie", c.Name+"=adas-token")
		gone := rec.Result().Cookies()
		if rec.Code != http.StatusNoContent || auth.loggedOut != "adas-token" ||
			len(gone) != 1 || gone[0].MaxAge != -1 || gone[0].Value != "" {
			t.Fatalf("got %d, logged out %q, cookies %+v", rec.Code, auth.loggedOut, gone)
		}
	}
}

// Who's calling, and for which tenant, comes from the session. Nothing a caller types changes it.
func TestIdentify(t *testing.T) {
	session := ada(false)
	members := &fakeMembers{}
	api := New(quiet, signer, &fakeAuth{session: session}, members, nil, false).Handler()
	cookie := "pulse_session=adas-token"

	rec := call(api, "GET", "/v1/members", "", "Cookie", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	claims, err := authn.NewVerifier(signer.Keys()).Verify(t.Context(), authn.Token(members.ctx))
	org, user := session.GetOrganizationId(), session.GetUserId()
	if err != nil || claims.Tenant.String() != org || claims.Subject != user {
		t.Fatalf("identity was sent %+v (err: %v), want Ada and her organization", claims, err)
	}
	// What she may do travels in the same token, exactly as the session said it.
	if want := session.GetPermissions(); !slices.Equal(claims.Permissions, want) {
		t.Fatalf("the token carries %v, and the session said %v", claims.Permissions, want)
	}
	rec = call(api, "GET", "/v1/me", "", "Cookie", cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"email":"ada@acme.test"`) ||
		!strings.Contains(rec.Body.String(), `"role":"member"`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}

	tests := []struct {
		name, method, path string
		headers            []string
		status             int
	}{
		{"no cookie", "GET", "/v1/members", nil, 401},
		{"a cookie we never set", "GET", "/v1/members", []string{"Cookie", "pulse_session=made-up"}, 401},
		{"another tenant in the URL", "GET", "/v1/organizations/" + uuid.NewV7().String() + "/members",
			[]string{"Cookie", cookie}, 404},
		{"an unverified user invites somebody", "POST", "/v1/invitations", []string{"Cookie", cookie}, 403},
		{"a form on another site posts for her", "POST", "/v1/invitations",
			[]string{"Cookie", cookie, "Sec-Fetch-Site", "cross-site"}, 403},
		{"an old browser, with only an Origin", "POST", "/v1/logout",
			[]string{"Cookie", cookie, "Origin", "https://evil.test"}, 403},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			members.ctx = nil
			rec := call(api, tt.method, tt.path, `{"email":"eve@evil.test","role":"owner"}`, tt.headers...)
			if rec.Code != tt.status || members.ctx != nil {
				t.Fatalf("got %d %s, and identity was called: %v", rec.Code, rec.Body, members.ctx != nil)
			}
		})
	}

	// Once Ada has confirmed her address, the same request goes through.
	session.Verified = true
	rec = call(api, "POST", "/v1/invitations", `{"email":"grace@acme.test","role":"member"}`,
		"Cookie", cookie, "Sec-Fetch-Site", "same-origin")
	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

// The gateway doesn't decide what a caller may do. It passes on what identity
// decided, word for word, with the status that goes with the code.
func TestRefusals(t *testing.T) {
	cookie := "pulse_session=adas-token"
	member := "/v1/members/" + uuid.NewV7().String()
	tests := []struct {
		name, method, path, body string
		err                      error // what identity answers
		status                   int
		want                     string
	}{
		{"a permission she doesn't have", "POST", "/v1/invitations", `{"email":"eve@acme.test"}`,
			coded(connect.CodePermissionDenied, "this needs the permission members:invite"), 403, "invite"},
		{"the last owner", "DELETE", member, "",
			coded(connect.CodeFailedPrecondition, "an organization keeps an owner"), 409, "an owner"},
		{"a role she can't give", "PUT", member + "/role", `{"role":"owner"}`,
			coded(connect.CodePermissionDenied, "that role can do more than yours"), 403, "more than yours"},
		{"removed", "DELETE", member, "", nil, 204, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			members := &fakeMembers{err: tt.err}
			api := New(quiet, signer, &fakeAuth{session: ada(true)}, members, nil, false).Handler()
			rec := call(api, tt.method, tt.path, tt.body, "Cookie", cookie)
			if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.want) || members.ctx == nil {
				t.Fatalf("got %d %s, want %d with %q", rec.Code, rec.Body, tt.status, tt.want)
			}
		})
	}
}

// An invitation is accepted with a session, or without one.
func TestAcceptInvitation(t *testing.T) {
	session := ada(true)
	auth := &fakeAuth{session: session}
	api := New(quiet, signer, auth, nil, nil, false).Handler()
	const body = `{"organization":"globex","token":"T","password":"horse-battery-staple"}`
	subject := func() string {
		claims, err := authn.NewVerifier(signer.Keys()).Verify(t.Context(), authn.Token(auth.ctx))
		if err != nil {
			t.Fatal(err)
		}
		return claims.Subject
	}

	// No cookie: identity hears from nobody, and the new account's session comes back in a cookie.
	rec := call(api, "POST", "/v1/invitations/accept", body)
	if rec.Code != http.StatusCreated || subject() != anonymous || len(rec.Result().Cookies()) != 1 {
		t.Fatalf("got %d %s, as %s", rec.Code, rec.Body, subject())
	}
	// With her cookie: identity hears from Ada, and she keeps the session she has.
	rec = call(api, "POST", "/v1/invitations/accept", body, "Cookie", "pulse_session=adas-token")
	cookies := len(rec.Result().Cookies())
	if rec.Code != http.StatusNoContent || subject() != session.GetUserId() || cookies != 0 {
		t.Fatalf("got %d %s, as %s", rec.Code, rec.Body, subject())
	}
	// A cookie that's no good isn't quietly treated as no cookie.
	rec = call(api, "POST", "/v1/invitations/accept", body, "Cookie", "pulse_session=made-up")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("got %d %s, want 401", rec.Code, rec.Body)
	}
}
