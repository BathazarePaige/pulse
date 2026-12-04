package identity

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// ssoStateTTL is how long somebody has to log in at their provider.
const ssoStateTTL = 10 * time.Minute

// providers remembers what each identity provider publishes about itself: where
// its endpoints are, and the keys it signs with. Asking is one request to the
// issuer, so we ask once.
type providers struct {
	client *http.Client
	known  sync.Map // issuer → *oidc.Provider
}

func newProviders(guard *egress.Guard) *providers {
	// The issuer is an address that a customer typed. Whatever answers there
	// gets five seconds, and no more.
	dial := guard.Dialer(5 * time.Second)
	// And only a public address answers: the guard that checks a monitor's
	// URL checks every connection to an issuer too, redirects included.
	transport := &http.Transport{DialContext: dial.DialContext}
	return &providers{client: &http.Client{Timeout: 5 * time.Second, Transport: transport}}
}

// get returns the provider at issuer, from its discovery document.
func (p *providers) get(ctx context.Context, issuer string) (*oidc.Provider, error) {
	if found, ok := p.known.Load(issuer); ok {
		return found.(*oidc.Provider), nil
	}
	found, err := oidc.NewProvider(oidc.ClientContext(ctx, p.client), issuer)
	if err != nil {
		return nil, err
	}
	p.known.Store(issuer, found)
	return found, nil
}

// oauth is our side of the provider's two endpoints, for one connection.
func (h *AuthHandler) oauth(c SSOConnection, provider *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{
		ClientID: c.ClientID, ClientSecret: c.ClientSecret, Endpoint: provider.Endpoint(),
		RedirectURL: h.baseURL + "/v1/sso/callback", Scopes: []string{oidc.ScopeOpenID, "email"},
	}
}

// ssoState is what we remember while a browser is away at the provider.
type ssoState struct {
	OrgID    uuid.UUID `json:"org_id"`
	Nonce    string    `json:"nonce"`
	Verifier string    `json:"verifier"`
}

// StartSSO begins a login at the identity provider of the organization with this slug.
func (h *AuthHandler) StartSSO(
	ctx context.Context, req *identityv1.StartSSORequest,
) (*identityv1.StartSSOResponse, error) {
	orgID, conn, err := h.store.SSOOf(ctx, req.GetOrganizationSlug())
	if err != nil {
		return nil, coded(err)
	}
	provider, err := h.idps.get(ctx, conn.Issuer)
	if err != nil {
		return nil, h.refuse(ctx, errProviderDown, err)
	}
	state, _ := newToken()
	waiting := ssoState{OrgID: orgID, Nonce: rand.Text(), Verifier: oauth2.GenerateVerifier()}
	if err := h.stash.Put(ctx, stashKey("sso:state", state), waiting, ssoStateTTL); err != nil {
		return nil, err
	}
	redirect := h.oauth(conn, provider).AuthCodeURL(state,
		oidc.Nonce(waiting.Nonce), oauth2.S256ChallengeOption(waiting.Verifier))
	return &identityv1.StartSSOResponse{RedirectUrl: redirect, State: state}, nil
}

// FinishSSO is where a browser comes back from the provider: with the state we
// gave it, and a code that we trade for an ID token.
func (h *AuthHandler) FinishSSO(
	ctx context.Context, req *identityv1.FinishSSORequest,
) (*identityv1.FinishSSOResponse, error) {
	var waiting ssoState
	// Take, and not Get: whatever happens next, this state is used up.
	if err := h.stash.Take(ctx, stashKey("sso:state", req.GetState()), &waiting); err != nil {
		return nil, coded(err)
	}
	conn, err := h.store.SSO(tenant.With(ctx, waiting.OrgID))
	if err != nil {
		return nil, coded(err)
	}
	provider, err := h.idps.get(ctx, conn.Issuer)
	if err != nil {
		return nil, h.refuse(ctx, errProviderDown, err)
	}
	// The code goes back to the provider, server to server, with our client
	// secret and the verifier that only we have.
	ctx = oidc.ClientContext(ctx, h.idps.client)
	proof := oauth2.VerifierOption(waiting.Verifier)
	token, err := h.oauth(conn, provider).Exchange(ctx, req.GetCode(), proof)
	if err != nil {
		return nil, h.refuse(ctx, errNotBelieved, err)
	}
	raw, _ := token.Extra("id_token").(string)
	// Verify checks the signature against the provider's keys, then the issuer,
	// the audience and the expiry. Nothing in the token is read before that.
	idToken, err := provider.Verifier(&oidc.Config{ClientID: conn.ClientID}).Verify(ctx, raw)
	if err != nil {
		return nil, h.refuse(ctx, errNotBelieved, err)
	}
	var claims struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return nil, err
	}
	switch {
	case idToken.Nonce != waiting.Nonce:
		err = errors.New("the nonce isn't the one we sent")
	case claims.Email == "" || !claims.Verified:
		err = errors.New("the provider hasn't verified an email address")
	}
	if err != nil {
		return nil, h.refuse(ctx, errNotBelieved, err)
	}
	email := strings.ToLower(claims.Email)
	user, err := h.store.SSOLogin(ctx, waiting.OrgID, conn, idToken.Subject, email)
	if err != nil {
		return nil, coded(err)
	}
	session, err := h.start(ctx, user, waiting.OrgID, evidence{Via: viaSSO})
	if err != nil {
		return nil, err
	}
	return &identityv1.FinishSSOResponse{Session: session}, nil
}

// The two things a caller hears when single sign-on fails. The reason is ours.
var (
	errProviderDown = connect.NewError(connect.CodeUnavailable,
		errors.New("the identity provider isn't answering"))
	errNotBelieved = connect.NewError(connect.CodeUnauthenticated,
		errors.New("the identity provider's answer doesn't check out"))
)

// refuse logs why a single sign-on step failed, and returns what the caller hears.
func (h *AuthHandler) refuse(ctx context.Context, answer *connect.Error, why error) error {
	h.log.WarnContext(ctx, "sso refused", "err", why, "request_id", rpc.RequestID(ctx))
	return answer
}

// SSOHandler serves SSOService, the contract in sso.proto.
type SSOHandler struct {
	store *PostgresStore
	idps  *providers
	local bool // on a laptop, an issuer may be plain http://localhost
	plan  Features
}

// Features says what the calling organization may use. entitled.Client is
// one, and a test brings its own.
type Features interface {
	Has(ctx context.Context, key string) (bool, error)
}

// NewSSOHandler returns an SSOHandler that knows the same providers as auth,
// and sets a connection up only for an organization that plan says may have
// one. With local, an issuer may be http://localhost, for development.
func NewSSOHandler(auth *AuthHandler, local bool, plan Features) *SSOHandler {
	return &SSOHandler{store: auth.store, idps: auth.idps, local: local, plan: plan}
}

// GetConnection returns the organization's connection, without its secret.
func (h *SSOHandler) GetConnection(
	ctx context.Context, req *identityv1.GetConnectionRequest,
) (*identityv1.GetConnectionResponse, error) {
	conn, err := h.store.SSO(ctx)
	if err != nil {
		return nil, coded(err)
	}
	return &identityv1.GetConnectionResponse{Connection: connectionToProto(conn)}, nil
}

// SetConnection checks a connection, asks its provider for its configuration,
// and stores it in place of the one the organization had.
func (h *SSOHandler) SetConnection(
	ctx context.Context, req *identityv1.SetConnectionRequest,
) (*identityv1.SetConnectionResponse, error) {
	// Only a new connection asks. One that's set up keeps working after a move
	// to a smaller plan, because its people may have no password to fall back on.
	on, err := h.plan.Has(ctx, entitled.SSO)
	if err != nil || !on {
		return nil, cmp.Or(err, entitled.Refuse(entitled.SSO, "your plan doesn't include single sign-on"))
	}
	in := req.GetConnection()
	issuer, err := url.Parse(in.GetIssuer())
	onLaptop := h.local && err == nil && issuer.Scheme == "http" && issuer.Hostname() == "localhost"
	if err != nil || (issuer.Scheme != "https" && !onLaptop) {
		return nil, invalid("issuer must be an https address")
	}
	if in.GetClientId() == "" || req.GetClientSecret() == "" {
		return nil, invalid("client_id and client_secret are required")
	}
	role, err := h.store.Role(ctx, in.GetDefaultRole())
	if err != nil {
		return nil, coded(err)
	}
	if err := mayGive(ctx, role.Permissions); err != nil {
		return nil, err
	}
	// One request to the provider now. So a typo is found today, by the person
	// who made it, and not at somebody's first login.
	if _, err := h.idps.get(ctx, in.GetIssuer()); err != nil {
		return nil, invalid("no OpenID Connect provider answers at that issuer")
	}
	conn := SSOConnection{
		Issuer: in.GetIssuer(), ClientID: in.GetClientId(), ClientSecret: req.GetClientSecret(),
		DefaultRole: role, Enforced: in.GetEnforced(),
	}
	if err := h.store.SetSSO(ctx, conn); err != nil {
		return nil, coded(err)
	}
	return &identityv1.SetConnectionResponse{Connection: connectionToProto(conn)}, nil
}

// RemoveConnection deletes the organization's connection. Passwords work again.
func (h *SSOHandler) RemoveConnection(
	ctx context.Context, req *identityv1.RemoveConnectionRequest,
) (*identityv1.RemoveConnectionResponse, error) {
	if err := h.store.RemoveSSO(ctx); err != nil {
		return nil, coded(err)
	}
	return &identityv1.RemoveConnectionResponse{}, nil
}

func connectionToProto(c SSOConnection) *identityv1.Connection {
	return &identityv1.Connection{
		Issuer: c.Issuer, ClientId: c.ClientID, DefaultRole: c.DefaultRole.Name, Enforced: c.Enforced,
	}
}
