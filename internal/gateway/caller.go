package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"uuid"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

// errBadKey is the one answer for a key that isn't valid, whatever the reason.
var errBadKey = connect.NewError(connect.CodeUnauthenticated, errors.New("that API key isn't valid"))

// bearer returns the API key in a request's Authorization header.
func bearer(r *http.Request) (string, bool) {
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return key, ok && key != ""
}

// caller lets in a request with an API key, or with a session. A key becomes
// the same internal token a session does, so no service behind us can tell
// how the caller got in, only who they are and what they may do.
func (a *API) caller(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, ok := bearer(r)
		if !ok {
			a.identify(next.ServeHTTP)(w, r)
			return
		}
		// A key we told to wait, and that didn't: no again, before we ask anybody anything.
		if wait, ok := a.waiting(key); ok {
			a.tooSoon(w, r, wait)
			return
		}
		ctx, found, err := a.keyed(r, key)
		switch {
		case errors.Is(err, errSuspended):
			a.suspended(w, r)
		case err != nil:
			a.fail(w, r, err)
		case !a.admit(w, r, a.forKey(ctx, r, found)...):
			a.remember(r, key, w.Header().Get("Retry-After"))
		default:
			next.ServeHTTP(w, r.WithContext(ctx))
		}
	})
}

// keyed asks identity whose key this is, and returns a context with a token
// for it: the key's organization, the key as the subject, its scopes as the
// permissions.
func (a *API) keyed(
	r *http.Request, key string,
) (context.Context, *identityv1.LookupAPIKeyResponse, error) {
	ctx, err := a.signed(r.Context(), authn.Claims{Subject: anonymous})
	if err != nil {
		return nil, nil, err
	}
	res, err := a.keys.LookupAPIKey(ctx, &identityv1.LookupAPIKeyRequest{Key: key})
	if connect.CodeOf(err) == connect.CodeNotFound {
		return nil, nil, errBadKey
	}
	if err != nil {
		return nil, nil, err
	}
	if res.GetSuspended() && !whileSuspended[r.Pattern] {
		return nil, nil, errSuspended
	}
	org, err := uuid.Parse(res.GetOrganizationId())
	if err != nil {
		return nil, nil, err
	}
	ctx, err = a.signed(r.Context(), authn.Claims{
		Tenant: org, Subject: authn.KeySubject + res.GetPrefix(), Permissions: res.GetScopes(),
	})
	return ctx, res, err
}
