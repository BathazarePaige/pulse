package authn

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"time"
	"uuid"

	"github.com/golang-jwt/jwt/v5"
)

const (
	issuer   = "pulse-gateway"  // who signs internal tokens
	audience = "pulse-services" // who they're for

	// TTL is how long a token lives. It only has to outlast one request.
	TTL = 60 * time.Second
	// leeway is how far two servers' clocks may disagree.
	leeway = 5 * time.Second
)

// payload is the JSON inside a token: the standard claims, and three of our own.
type payload struct {
	jwt.RegisteredClaims
	Tenant      string   `json:"tenant,omitempty"`
	Name        string   `json:"name,omitempty"`
	Permissions []string `json:"permissions"`
}

// A Signer makes internal tokens. Only the gateway has one, because only the
// gateway holds the private key.
type Signer struct {
	key ed25519.PrivateKey
	kid string
	now func() time.Time
}

// NewSigner returns a Signer that signs with key.
func NewSigner(key ed25519.PrivateKey) *Signer {
	return &Signer{key: key, kid: KeyID(public(key)), now: time.Now}
}

// Keys returns the public half of the signer's key, for the services that verify.
func (s *Signer) Keys() Keys {
	return Keys{s.kid: public(s.key)}
}

// Sign returns a token that says c, and stops being valid after TTL.
func (s *Signer) Sign(c Claims) (string, error) {
	now := s.now()
	p := payload{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Audience:  jwt.ClaimStrings{audience},
			Subject:   c.Subject,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(TTL)),
		},
		Name:        c.Name,
		Permissions: append([]string{}, c.Permissions...), // a list, even when it's empty
	}
	if c.Tenant != uuid.Nil() {
		p.Tenant = c.Tenant.String()
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, p)
	token.Header["kid"] = s.kid
	return token.SignedString(s.key)
}

// A KeySource finds the public key with an ID, wherever the keys are kept.
type KeySource interface {
	Key(ctx context.Context, kid string) (ed25519.PublicKey, error)
}

// A Verifier checks internal tokens. Every service has one.
type Verifier struct {
	keys   KeySource
	parser *jwt.Parser
}

// NewVerifier returns a Verifier that trusts the keys in keys, and nothing else.
func NewVerifier(keys KeySource) *Verifier {
	return &Verifier{keys: keys, parser: jwt.NewParser(
		jwt.WithValidMethods([]string{"EdDSA"}),
		jwt.WithIssuer(issuer),
		jwt.WithAudience(audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(leeway),
	)}
}

// Verify returns what a token says, once its signature and its claims check out.
func (v *Verifier) Verify(ctx context.Context, token string) (Claims, error) {
	var p payload
	_, err := v.parser.ParseWithClaims(token, &p, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.keys.Key(ctx, kid)
	})
	if err != nil {
		return Claims{}, err
	}
	c := Claims{Subject: p.Subject, Name: p.Name, Permissions: p.Permissions, Expires: p.ExpiresAt.Time}
	if p.Tenant != "" {
		if c.Tenant, err = uuid.Parse(p.Tenant); err != nil {
			return Claims{}, fmt.Errorf("token: tenant: %w", err)
		}
	}
	return c, nil
}
