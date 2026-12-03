package gateway

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"uuid"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

// anonymous is who a caller is before there's a session.
const anonymous = "anonymous"

// errNoSession is the 401 for a request without a session that's still good.
var errNoSession = connect.NewError(connect.CodeUnauthenticated, errors.New("log in first"))

// errPeopleOnly is the 403 for an API key on a route that's only for people:
// their inbox, their two factors, the team, the keys, the bill.
var errPeopleOnly = connect.NewError(connect.CodePermissionDenied,
	errors.New("this route is for people signed in to Pulse, not API keys"))

// signed returns ctx with a fresh internal token that says claims.
func (a *API) signed(ctx context.Context, claims authn.Claims) (context.Context, error) {
	token, err := a.tokens.Sign(claims)
	if err != nil {
		return nil, err
	}
	return authn.WithToken(ctx, token), nil
}

// anonymous serves the routes that come before a session: sign-up, login, and the
// link in an email. Their token names nobody, and no tenant.
func (a *API) anonymous(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, err := a.signed(r.Context(), authn.Claims{Subject: anonymous})
		if err != nil {
			a.fail(w, r, err)
			return
		}
		next(w, r.WithContext(ctx))
	}
}

type sessionKey struct{}

// identify decides who a request is from and which tenant it works for, and signs
// a token that says so. It's the only place in Pulse where that's decided, and it
// reads one thing: the session cookie. Never the URL, and never the body. It's
// also where an organization's state decides which routes it may use.
func (a *API) identify(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, err := a.session(r)
		var held *heldBack
		switch {
		case errors.As(err, &held):
			if held.retry > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(held.retry))
			}
			answer(w, r, held.kind, held.detail, nil)
		case err != nil:
			a.fail(w, r, err)
		default:
			r = r.WithContext(ctx)
			if a.admit(w, r, policy{"person", "gateway:rate:user:" + sessionOf(r).GetUserId(), personLimit}) {
				next(w, r)
			}
		}
	}
}

// heldBack is a route the organization's state doesn't allow: what it hears instead.
type heldBack = standing

// session looks up the request's session, with an anonymous token of its own,
// and returns a context with a fresh token that says who's calling. A request
// that lasts, like a stream, asks again whenever its token runs out.
func (a *API) session(r *http.Request) (context.Context, error) {
	cookie, err := r.Cookie(a.cookieName())
	if _, key := bearer(r); err != nil && key {
		return nil, errPeopleOnly
	}
	if err != nil {
		return nil, errNoSession
	}
	ctx, err := a.signed(r.Context(), authn.Claims{Subject: anonymous})
	if err != nil {
		return nil, err
	}
	res, err := a.auth.LookupSession(ctx, &identityv1.LookupSessionRequest{Token: cookie.Value})
	if connect.CodeOf(err) == connect.CodeNotFound {
		return nil, errNoSession
	}
	if err != nil {
		return nil, err
	}
	session := res.GetSession()
	if st, ok := states[session.GetState()]; ok && !st.routes[r.Pattern] {
		return nil, &st
	}
	tenantID, err := uuid.Parse(session.GetOrganizationId())
	if err != nil {
		return nil, err
	}
	ctx, err = a.signed(r.Context(), authn.Claims{
		Tenant: tenantID, Subject: session.GetUserId(), Name: session.GetEmail(),
		Permissions: session.GetPermissions(),
	})
	if err != nil {
		return nil, err
	}
	return context.WithValue(ctx, sessionKey{}, session), nil
}

// A standing is what an organization's state lets a session do: the routes
// it may use, and what every other route answers.
type standing struct {
	routes map[string]bool
	kind   kind
	detail string
	retry  int // seconds: worth trying again this soon
}

func (s *standing) Error() string { return s.detail }

// routes is a set of route patterns. Every state allows the person to see who
// they are, where their organization is, and their other organizations.
func routes(more ...string) map[string]bool {
	set := map[string]bool{
		"GET /v1/me": true, "GET /v1/organization": true, "GET /v1/organizations": true,
		"POST /v1/switch": true,
	}
	for _, pattern := range more {
		set[pattern] = true
	}
	return set
}

// A copy of everything: asking for one, seeing where it stands, and taking it.
var copies = []string{
	"POST /v1/exports", "GET /v1/exports", "GET /v1/exports/{id}", "GET /v1/exports/{id}/download",
}

// The bill: what's owed, and a way to pay it.
var bill = []string{
	"GET /v1/subscription", "GET /v1/invoices", "GET /v1/invoices/{id}", "PUT /v1/payment-method",
}

// states is what each state of an organization allows, in one place. Active
// isn't here: it allows everything. In every other state, a route that isn't
// listed answers with the state's problem, so a new route is closed by default.
var states = map[string]standing{
	"setting_up": {routes(), notReady, "it's being set up, and will be ready in a moment", 2},
	"suspended": {routes(append(append(bill, copies...), "POST /v1/organization/close")...), paymentRequired,
		"suspended until the open invoice is paid", 0},
	"closing": {routes(), accountClosed, "it's closing", 0},
	// While it's kept, an owner can still bring it back, or take its trail and a copy with them.
	"closed": {routes(append(append(bill, copies...),
		"POST /v1/organization/reopen", "GET /v1/audit/export")...),
		accountClosed, "it's closed: an owner can bring it back while it's kept", 0},
	"expired": {routes(), accountClosed, "it's closed, and no longer kept", 0},
	"erased":  {routes(), accountClosed, "it's been erased", 0},
	"failed":  {routes(), accountClosed, "its setup couldn't finish, and was undone", 0},
}

// sessionOf returns the session that identify found for this request.
func sessionOf(r *http.Request) *identityv1.Session {
	session, _ := r.Context().Value(sessionKey{}).(*identityv1.Session)
	return session
}

// optional is identify for a caller who has a session cookie, and anonymous for
// one who hasn't. An invitation can be accepted either way.
func (a *API) optional(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(a.cookieName()); err != nil {
			a.anonymous(next)(w, r)
			return
		}
		a.identify(next)(w, r)
	}
}

// verified is identify, plus one rule: the user has confirmed their email address.
func (a *API) verified(next http.HandlerFunc) http.HandlerFunc {
	return a.identify(func(w http.ResponseWriter, r *http.Request) {
		if !sessionOf(r).GetVerified() {
			err := errors.New("confirm your email address first")
			a.fail(w, r, connect.NewError(connect.CodePermissionDenied, err))
			return
		}
		next(w, r)
	})
}
