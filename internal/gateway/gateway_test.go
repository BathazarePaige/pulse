package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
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

// fakeMembers stands in for identity's members, and keeps the context of the last call.
type fakeMembers struct {
	ctx context.Context
}

func (f *fakeMembers) AddMember(
	ctx context.Context, _ *identityv1.AddMemberRequest,
) (*identityv1.AddMemberResponse, error) {
	f.ctx = ctx
	return &identityv1.AddMemberResponse{}, nil
}

func (f *fakeMembers) ListMembers(
	ctx context.Context, _ *identityv1.ListMembersRequest,
) (*identityv1.ListMembersResponse, error) {
	f.ctx = ctx
	return &identityv1.ListMembersResponse{}, nil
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
			rec := call(New(quiet, signer, auth, nil, false).Handler(), method, path, `{}`)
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
		rec := call(New(quiet, signer, auth, nil, false).Handler(), "POST", "/v1/signup", body)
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
		api := New(quiet, signer, auth, nil, secure).Handler()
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
	api := New(quiet, signer, &fakeAuth{session: session}, members, false).Handler()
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
	rec = call(api, "GET", "/v1/me", "", "Cookie", cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"email":"ada@acme.test"`) {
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
		{"an unverified user adds a member", "POST", "/v1/members", []string{"Cookie", cookie}, 403},
		{"a form on another site posts for her", "POST", "/v1/members",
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
	rec = call(api, "POST", "/v1/members", `{"email":"grace@acme.test","role":"member"}`,
		"Cookie", cookie, "Sec-Fetch-Site", "same-origin")
	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}
