package authn

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/golang-jwt/jwt/v5"

	"github.com/dev-marker/pulse/internal/platform/authz"
)

// Who signs internal tokens. Each issuer has its own key, and its own JWKS.
const (
	Gateway = "pulse-gateway" // for customers: people signed in, and API keys
	Admin   = "pulse-admin"   // for Pulse's own staff
)

const (
	audience = "pulse-services" // who tokens are for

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
	Acting      string   `json:"acting,omitempty"`
}

// A Signer makes internal tokens. The gateway has one, and admin has another,
// each with a private key of its own.
type Signer struct {
	key    ed25519.PrivateKey
	kid    string
	issuer string
	now    func() time.Time
}

// NewSigner returns the gateway's Signer, which signs with key.
func NewSigner(key ed25519.PrivateKey) *Signer {
	return &Signer{key: key, kid: KeyID(public(key)), issuer: Gateway, now: time.Now}
}

// NewStaffSigner returns admin's Signer, which signs with key.
func NewStaffSigner(key ed25519.PrivateKey) *Signer {
	return &Signer{key: key, kid: KeyID(public(key)), issuer: Admin, now: time.Now}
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
			Issuer:    s.issuer,
			Audience:  jwt.ClaimStrings{audience},
			Subject:   c.Subject,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(TTL)),
		},
		Name:        c.Name,
		Permissions: append([]string{}, c.Permissions...), // a list, even when it's empty
		Acting:      c.Acting,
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
	gateway, staff KeySource
	callers        *Callers
	parser         *jwt.Parser
}

// NewVerifier returns a Verifier that trusts the gateway's keys, and nothing
// else. It refuses every staff token until it trusts admin's keys too.
func NewVerifier(gateway KeySource) *Verifier {
	return &Verifier{gateway: gateway, parser: jwt.NewParser(
		jwt.WithValidMethods([]string{"EdDSA"}),
		jwt.WithAudience(audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(leeway),
	)}
}

// WithStaff returns v, trusting the keys admin signs staff tokens with.
func (v *Verifier) WithStaff(staff KeySource) *Verifier {
	v.staff = staff
	return v
}

// WithCallers returns v, checking the tokens services sign for each other.
func (v *Verifier) WithCallers(callers *Callers) *Verifier {
	v.callers = callers
	return v
}

// Caller returns the service that signed a caller's token, when it's one of
// allowed, and the token was made for audience. Without Callers, nobody is.
func (v *Verifier) Caller(ctx context.Context, token, audience string, allowed []string) (string, error) {
	if v.callers == nil {
		return "", ErrNotACaller
	}
	return v.callers.Verify(ctx, token, audience, allowed)
}

// Verify returns what a token says, once its signature and its claims check out.
func (v *Verifier) Verify(ctx context.Context, token string) (Claims, error) {
	var p payload
	_, err := v.parser.ParseWithClaims(token, &p, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		// The claims are read, not yet believed: the issuer only picks the keys.
		switch {
		case p.Issuer == Gateway:
			return v.gateway.Key(ctx, kid)
		case p.Issuer == Admin && v.staff != nil:
			return v.staff.Key(ctx, kid)
		}
		return nil, fmt.Errorf("%w: issuer %q", ErrNotBelieved, p.Issuer)
	})
	if err != nil {
		return Claims{}, err
	}
	c := Claims{
		Subject: p.Subject, Name: p.Name, Permissions: p.Permissions, Expires: p.ExpiresAt.Time,
		Staff: p.Issuer == Admin, Acting: p.Acting,
	}
	if p.Tenant != "" {
		if c.Tenant, err = uuid.Parse(p.Tenant); err != nil {
			return Claims{}, fmt.Errorf("token: tenant: %w", err)
		}
	}
	if err := believe(c); err != nil {
		return Claims{}, err
	}
	return c, nil
}

// ErrNotBelieved is a token whose signature is good, from an issuer that may
// not say what it says.
var ErrNotBelieved = errors.New("token: not believed")

// believe is the one rule about who may grant what. A customer's permissions
// come from the gateway, and a staff permission only from admin. Admin grants
// a customer's permissions only to staff working inside that tenant, and a
// token never mixes the two kinds.
func believe(c Claims) error {
	staff := slices.ContainsFunc(c.Permissions, authz.IsStaff)
	customer := slices.ContainsFunc(c.Permissions, func(p string) bool { return !authz.IsStaff(p) })
	switch {
	case !c.Staff && (staff || c.Acting != ""):
		return fmt.Errorf("%w: the gateway can't grant staff permissions", ErrNotBelieved)
	case c.Staff && !strings.HasPrefix(c.Subject, StaffSubject):
		return fmt.Errorf("%w: admin signs for staff only", ErrNotBelieved)
	case staff && customer:
		return fmt.Errorf("%w: staff and customer permissions together", ErrNotBelieved)
	case c.Staff && customer && (c.Acting == "" || c.Tenant == uuid.Nil()):
		return fmt.Errorf("%w: a customer's permissions, outside an access", ErrNotBelieved)
	}
	return nil
}
