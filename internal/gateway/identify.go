package gateway

import (
	"context"
	"errors"
	"net/http"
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
// also where a suspended organization is stopped.
func (a *API) identify(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, err := a.session(r)
		switch {
		case errors.Is(err, errSuspended):
			a.suspended(w, r)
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

// errSuspended means the session's organization is suspended, and the route
// isn't one it may still use.
var errSuspended = errors.New("suspended")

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
	if session.GetSuspended() && !whileSuspended[r.Pattern] {
		return nil, errSuspended
	}
	tenantID, err := uuid.Parse(session.GetOrganizationId())
	if err != nil {
		return nil, err
	}
	ctx, err = a.signed(r.Context(), authn.Claims{
		Tenant: tenantID, Subject: session.GetUserId(), Permissions: session.GetPermissions(),
	})
	if err != nil {
		return nil, err
	}
	return context.WithValue(ctx, sessionKey{}, session), nil
}

// whileSuspended is every route an organization that billing has suspended
// can still use: to see who it is, what it owes, and to pay it. Logging in and
// out need no session at all. Every other route answers 402.
var whileSuspended = map[string]bool{
	"GET /v1/me":             true,
	"GET /v1/subscription":   true,
	"GET /v1/invoices":       true,
	"GET /v1/invoices/{id}":  true,
	"PUT /v1/payment-method": true,
}

// suspended answers 402 Payment Required, and says what would fix it.
func (a *API) suspended(w http.ResponseWriter, r *http.Request) {
	answer(w, r, paymentRequired, "suspended until the open invoice is paid", nil)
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
