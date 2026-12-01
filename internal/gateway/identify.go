package gateway

import (
	"errors"
	"net/http"
	"uuid"

	"connectrpc.com/connect"

	"github.com/dev-marker/pulse/internal/platform/authn"
)

// anonymous is who every caller is, until there's a login.
const anonymous = "anonymous"

// identify decides who a request is from and which tenant it works for, and signs
// a token that says so. It's the only place in Pulse where that's decided.
// Today the tenant is the organization in the URL. Sessions replace that.
func (a *API) identify(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims := authn.Claims{Subject: anonymous}
		if org := r.PathValue("org"); org != "" {
			id, err := uuid.Parse(org)
			if err != nil {
				err = errors.New("the organization in the path must be a UUID")
				a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
				return
			}
			claims.Tenant = id
		}
		token, err := a.tokens.Sign(claims)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		next(w, r.WithContext(authn.WithToken(r.Context(), token)))
	}
}
