package authn

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// ServiceKeysPath is where every service publishes the public half of its own key.
const ServiceKeysPath = "/.well-known/service-keys.json"

// ErrNotACaller is a call from a service that the rule doesn't name, or from
// something that can't prove it's one of ours.
var ErrNotACaller = errors.New("authn: not a caller this RPC allows")

// A Service is one of our programs, with a key of its own. Every copy of it
// has the same key, and it signs a short token for each call it makes.
type Service struct {
	name string
	key  ed25519.PrivateKey
	kid  string
	now  func() time.Time
}

// NewService returns the service called name, which signs with key.
func NewService(name string, key ed25519.PrivateKey) *Service {
	return &Service{name: name, key: key, kid: KeyID(public(key)), now: time.Now}
}

// ServiceFrom returns the service called name, with the key in encoded. With
// none, on a laptop, it makes a new key: services that fetch its public half
// get the new one, after a restart too.
func ServiceFrom(name, encoded string) (*Service, error) {
	if encoded == "" {
		return NewService(name, NewKey()), nil
	}
	key, err := ParseKey(encoded)
	if err != nil {
		return nil, fmt.Errorf("SERVICE_KEY: %w", err)
	}
	return NewService(name, key), nil
}

// Name is the service's name, like identity.
func (s *Service) Name() string { return s.name }

// Keys returns the public half of the service's key, for the services it calls.
func (s *Service) Keys() Keys {
	return Keys{s.kid: public(s.key)}
}

// Sign returns a token that says this service is calling audience.
func (s *Service) Sign(audience string) (string, error) {
	now := s.now()
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.RegisteredClaims{
		Issuer:    s.name,
		Audience:  jwt.ClaimStrings{audience},
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(TTL)),
	})
	token.Header["kid"] = s.kid
	return token.SignedString(s.key)
}

// Callers checks the tokens that services sign when they call this one.
type Callers struct {
	keysOf func(service string) KeySource
}

// NewCallers returns Callers that find a service's public keys with keysOf.
func NewCallers(keysOf func(service string) KeySource) *Callers {
	return &Callers{keysOf: keysOf}
}

// Published finds each service's keys where it publishes them: at its own
// address, which where returns. Each one is fetched once, and kept.
func Published(where func(service string) string, log *slog.Logger) func(string) KeySource {
	var mu sync.Mutex
	known := map[string]*Remote{}
	return func(service string) KeySource {
		mu.Lock()
		defer mu.Unlock()
		if known[service] == nil {
			known[service] = NewRemote(where(service)+ServiceKeysPath, log)
		}
		return known[service]
	}
}

// Verify returns the service that signed token, if it's one of allowed and
// the token was made for audience.
func (c *Callers) Verify(ctx context.Context, token, audience string, allowed []string) (string, error) {
	var claims jwt.RegisteredClaims
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithAudience(audience),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(leeway))
	_, err := parser.ParseWithClaims(token, &claims, func(t *jwt.Token) (any, error) {
		// The issuer isn't believed yet. It only says whose keys to check against,
		// and only a service the rule names is looked up at all.
		if !slices.Contains(allowed, claims.Issuer) {
			return nil, fmt.Errorf("%w: %q", ErrNotACaller, claims.Issuer)
		}
		kid, _ := t.Header["kid"].(string)
		return c.keysOf(claims.Issuer).Key(ctx, kid)
	})
	if err != nil {
		return "", err
	}
	return claims.Issuer, nil
}
