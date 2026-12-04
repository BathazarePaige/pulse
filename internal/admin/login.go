package admin

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Cookies on admin's own address: the staff session, and a sign-in on its way.
const (
	sessionCookie = "pulse_staff"
	loginCookie   = "pulse_staff_login"
)

// Login signs staff in through the company's identity provider. We never
// see a password, and we keep none: whoever the provider stops vouching for
// can't sign in to Pulse either.
type Login struct {
	issuer, clientID, secret, base string
	store                          *Store
	log                            *slog.Logger

	mu       sync.Mutex
	provider *oidc.Provider // found on the first sign-in, so admin starts without it
}

// NewLogin returns staff sign-in through the provider at issuer. base is
// where staff reach admin: the provider sends them back there.
func NewLogin(issuer, clientID, secret, base string, store *Store, log *slog.Logger) *Login {
	return &Login{issuer: issuer, clientID: clientID, secret: secret, base: base, store: store, log: log}
}

func (l *Login) oauth(ctx context.Context) (*oauth2.Config, *oidc.Provider, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.provider == nil {
		p, err := oidc.NewProvider(ctx, l.issuer)
		if err != nil {
			return nil, nil, err
		}
		l.provider = p
	}
	return &oauth2.Config{
		ClientID: l.clientID, ClientSecret: l.secret, Endpoint: l.provider.Endpoint(),
		RedirectURL: l.base + "/auth/callback", Scopes: []string{oidc.ScopeOpenID, "email", "profile"},
	}, l.provider, nil
}

// start sends the browser to the identity provider, with a state, a nonce
// and a PKCE verifier kept in a short cookie that only the callback reads.
func (l *Login) start(w http.ResponseWriter, r *http.Request) {
	cfg, _, err := l.oauth(r.Context())
	if err != nil {
		l.log.Error("admin: identity provider unreachable", "err", err)
		http.Error(w, "the identity provider can't be reached", http.StatusBadGateway)
		return
	}
	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	http.SetCookie(w, &http.Cookie{
		Name: loginCookie, Value: state + "." + nonce + "." + verifier, Path: "/auth", MaxAge: 600,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: l.secure(),
	})
	to := cfg.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	http.Redirect(w, r, to, http.StatusFound)
}

// callback is where the provider sends the browser back. The code becomes
// an ID token, the token names an address, and the address must be one of
// our staff who hasn't left.
func (l *Login) callback(w http.ResponseWriter, r *http.Request) {
	var parts []string
	if waiting, err := r.Cookie(loginCookie); err == nil {
		parts = strings.Split(waiting.Value, ".")
	}
	if len(parts) != 3 || parts[0] != r.URL.Query().Get("state") {
		http.Error(w, "this sign-in wasn't started here", http.StatusBadRequest)
		return
	}
	nonce, verifier := parts[1], parts[2]
	http.SetCookie(w, &http.Cookie{Name: loginCookie, Path: "/auth", MaxAge: -1})
	cfg, provider, err := l.oauth(r.Context())
	if err != nil {
		http.Error(w, "the identity provider can't be reached", http.StatusBadGateway)
		return
	}
	token, err := cfg.Exchange(r.Context(), r.URL.Query().Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		http.Error(w, "the identity provider refused the code", http.StatusUnauthorized)
		return
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := provider.Verifier(&oidc.Config{ClientID: l.clientID}).Verify(r.Context(), raw)
	var claims struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
	}
	if err != nil || id.Nonce != nonce || id.Claims(&claims) != nil || !claims.Verified {
		http.Error(w, "the identity provider's answer doesn't check out", http.StatusUnauthorized)
		return
	}
	who, session, err := l.store.SignIn(r.Context(), claims.Email)
	if errors.Is(err, ErrNotStaff) {
		l.log.Warn("admin: sign-in refused", "email", claims.Email)
		http.Error(w, "you're not on Pulse's staff", http.StatusForbidden)
		return
	}
	if err != nil {
		l.log.Error("admin: sign-in failed", "err", err)
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}
	l.log.Info("admin: signed in", "staff", who.Email, "role", who.Role)
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: session, Path: "/", MaxAge: int(SessionLife.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: l.secure(),
	})
	http.Redirect(w, r, "/", http.StatusFound)
}

// secure is whether cookies may only travel over HTTPS: everywhere but a laptop.
func (l *Login) secure() bool {
	return strings.HasPrefix(l.base, "https://")
}
