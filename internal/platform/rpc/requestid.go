// Package rpc is what every Pulse service puts around its ConnectRPC calls:
// a request ID, a log line, a deadline, and errors with a code.
package rpc

import (
	"context"
	"crypto/rand"
)

// HeaderRequestID carries a request's ID from one service to the next.
const HeaderRequestID = "X-Request-Id"

type requestIDKey struct{}

// WithRequestID returns a context that carries id.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID returns the ID that ctx carries, or "" when it has none.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// NewRequestID returns a random ID, 26 letters and digits.
func NewRequestID() string {
	return rand.Text()
}
