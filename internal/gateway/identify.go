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
// reads one thing: the session cookie. Never the URL, and never the body.
func (a *API) identify(next http.HandlerFunc) http.HandlerFunc {
	return a.anonymous(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(a.cookieName())
		if err != nil {
			a.fail(w, r, errNoSession)
			return
		}
		req := &identityv1.LookupSessionRequest{Token: cookie.Value}
		res, err := a.auth.LookupSession(r.Context(), req)
		if connect.CodeOf(err) == connect.CodeNotFound {
			err = errNoSession
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		session := res.GetSession()
		tenantID, err := uuid.Parse(session.GetOrganizationId())
		if err != nil {
			a.fail(w, r, err)
			return
		}
		ctx, err := a.signed(r.Context(), authn.Claims{
			Tenant: tenantID, Subject: session.GetUserId(), Permissions: session.GetPermissions(),
		})
		if err != nil {
			a.fail(w, r, err)
			return
		}
		next(w, r.WithContext(context.WithValue(ctx, sessionKey{}, session)))
	})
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
