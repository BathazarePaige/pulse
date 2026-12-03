package rpc

import "context"

// The headers that carry where a request came from, from the gateway to every
// service behind it.
const (
	HeaderAddress = "Pulse-Client-Address"
	HeaderClient  = "Pulse-Client"
)

// An Origin is where a request came from, as the gateway saw it. It's for the
// record, and nothing decides anything on it.
type Origin struct {
	Address string // the client's address, past our own proxies
	Client  string // what the client says it is, like curl/8.17.0
}

type originKey struct{}

// WithOrigin returns a context that carries o.
func WithOrigin(ctx context.Context, o Origin) context.Context {
	return context.WithValue(ctx, originKey{}, o)
}

// OriginOf returns where the request in ctx came from: empty for work that
// no request started.
func OriginOf(ctx context.Context) Origin {
	o, _ := ctx.Value(originKey{}).(Origin)
	return o
}
