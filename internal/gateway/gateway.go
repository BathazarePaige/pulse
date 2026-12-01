// Package gateway is Pulse's only public door: REST and JSON on the outside,
// ConnectRPC to the services on the inside.
package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"connectrpc.com/connect"

	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

// API holds the public routes, and the clients they call.
type API struct {
	log     *slog.Logger
	tokens  *authn.Signer
	auth    identityv1connect.AuthServiceClient
	members identityv1connect.MemberServiceClient
	secure  bool // cookies are for HTTPS only: everywhere but on a laptop
}

// New returns the API. It reaches identity through auth and members.
func New(
	log *slog.Logger,
	tokens *authn.Signer,
	auth identityv1connect.AuthServiceClient,
	members identityv1connect.MemberServiceClient,
	secure bool,
) *API {
	return &API{log: log, tokens: tokens, auth: auth, members: members, secure: secure}
}

// Handler returns every public route, behind the request ID and the log line.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/signup", a.anonymous(a.signUp))
	mux.HandleFunc("POST /v1/login", a.anonymous(a.logIn))
	mux.HandleFunc("POST /v1/logout", a.anonymous(a.logOut))
	mux.HandleFunc("GET /v1/verify-email", a.anonymous(a.verifyEmail))
	mux.HandleFunc("POST /v1/password-reset", a.anonymous(a.requestReset))
	mux.HandleFunc("POST /v1/password-reset/confirm", a.anonymous(a.resetPassword))
	mux.HandleFunc("GET /v1/me", a.identify(a.me))
	mux.HandleFunc("GET /v1/members", a.identify(a.listMembers))
	mux.HandleFunc("POST /v1/members", a.verified(a.addMember))

	// A request that changes something, and comes from another site, stops here.
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := errors.New("this request came from another site")
		a.fail(w, r, connect.NewError(connect.CodePermissionDenied, err))
	}))
	return a.observe(csrf.Handler(mux))
}

// decode reads one JSON object of at most a megabyte, and refuses fields it doesn't know.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid body: %w", err)
	}
	if dec.More() {
		return errors.New("invalid body: one JSON object, and nothing after it")
	}
	return nil
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
