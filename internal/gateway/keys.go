package gateway

import (
	"net/http"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
)

// The routes where people manage keys. They take a session and never a key,
// so a leaked key can't make itself another one.

func (a *API) listKeys(w http.ResponseWriter, r *http.Request) {
	res, err := a.keys.ListAPIKeys(r.Context(), &identityv1.ListAPIKeysRequest{})
	a.reply(w, r, http.StatusOK, res, err)
}

func (a *API) createKey(w http.ResponseWriter, r *http.Request) {
	in := &identityv1.CreateAPIKeyRequest{}
	if a.read(w, r, in) {
		res, err := a.keys.CreateAPIKey(r.Context(), in)
		a.reply(w, r, http.StatusCreated, res, err)
	}
}

func (a *API) rotateKey(w http.ResponseWriter, r *http.Request) {
	in := &identityv1.RotateAPIKeyRequest{}
	if a.read(w, r, in) {
		in.Id = r.PathValue("id")
		res, err := a.keys.RotateAPIKey(r.Context(), in)
		a.reply(w, r, http.StatusOK, res, err)
	}
}

func (a *API) revokeKey(w http.ResponseWriter, r *http.Request) {
	res, err := a.keys.RevokeAPIKey(r.Context(), &identityv1.RevokeAPIKeyRequest{Id: r.PathValue("id")})
	a.reply(w, r, http.StatusOK, res, err)
}
