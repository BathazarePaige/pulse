// Package authn is how a Pulse service knows who's calling: a short-lived token
// that the gateway signs for a customer, or admin for a member of our staff,
// and that every service checks for itself.
package authn

import (
	"context"
	"strings"
	"time"
	"uuid"
)

// Claims is what an internal token says about a call.
type Claims struct {
	Tenant      uuid.UUID // the nil UUID when the call isn't for a tenant
	Subject     string    // who's calling
	Name        string    // how a customer would know them: an address, or a key's name
	Permissions []string  // what they may do
	Expires     time.Time // when the token stops being good
	Staff       bool      // signed by admin, for a member of Pulse's staff
	Acting      string    // staff working inside the tenant: the access they asked for
}

// KeySubject starts the subject of every token the gateway signs for an API
// key, so a service can tell a program from a person.
const KeySubject = "key:"

// StaffSubject starts the subject of every token admin signs.
const StaffSubject = "staff:"

// Key reports whether the token was signed for an API key, and not a person.
func (c Claims) Key() bool {
	return strings.HasPrefix(c.Subject, KeySubject)
}

type (
	claimsKey struct{}
	tokenKey  struct{}
)

// With returns a context that knows who's calling.
func With(ctx context.Context, c Claims) context.Context {
	return context.WithValue(ctx, claimsKey{}, c)
}

// From returns who's calling, and false when no token has been verified.
func From(ctx context.Context) (Claims, bool) {
	c, ok := ctx.Value(claimsKey{}).(Claims)
	return c, ok
}

// WithToken returns a context that carries a signed token, for the calls it makes.
func WithToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, tokenKey{}, token)
}

// Token returns the signed token that ctx carries, or "" when it has none.
func Token(ctx context.Context) string {
	token, _ := ctx.Value(tokenKey{}).(string)
	return token
}

type callerKey struct{}

// WithCaller returns ctx for a call made by the service called name.
func WithCaller(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, callerKey{}, name)
}

// Caller returns the service that made the call, when a service proved it did.
func Caller(ctx context.Context) string {
	name, _ := ctx.Value(callerKey{}).(string)
	return name
}
