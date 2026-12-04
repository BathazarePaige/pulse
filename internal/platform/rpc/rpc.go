package rpc

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"connectrpc.com/otelconnect"
	"go.opentelemetry.io/otel/trace"

	"github.com/dev-marker/pulse/internal/platform/authn"
)

// HandlerOptions is what every Pulse handler is built with: a request ID, a checked token,
// the permission its contract asks for, a log line per call, and a panic turned into
// an internal error. Every one of them covers a unary call and a stream alike.
func HandlerOptions(log *slog.Logger, tokens *authn.Verifier) connect.HandlerOption {
	return connect.WithHandlerOptions(
		// Gates run before a message is read: a call they refuse costs nothing.
		connect.WithRequestGate(requestID),
		connect.WithRequestGate(authenticate(log, tokens)),
		connect.WithRequestGate(authorize(log)),
		connect.WithInterceptors(traced(), logging{log}, lifetime{}),
		recovered(log),
	)
}

// traced gives every call a span, on both sides, and its numbers: how many,
// how they ended, how long they took. Inside Pulse a caller's trace is believed,
// because every caller is one of ours, with a token to prove it. A call made
// outside any trace, like a cache asking every few seconds, isn't followed.
func traced() *otelconnect.Interceptor {
	i, err := otelconnect.NewInterceptor(otelconnect.WithTrustRemote(),
		otelconnect.WithFilter(func(ctx context.Context, spec connect.Spec) bool {
			return !spec.IsClient || trace.SpanContextFromContext(ctx).IsValid()
		}))
	if err != nil {
		panic(err) // it only fails on options that don't go together
	}
	return i
}

// self is the service this program is. Every call it makes says so.
var self atomic.Pointer[authn.Service]

// CallAs makes every client built after it sign its calls as s. A program
// is one service, so it says which, once, as it starts.
func CallAs(s *authn.Service) {
	self.Store(s)
}

// DefaultTimeout is how long a call may take when nobody set a deadline for it.
const DefaultTimeout = 2 * time.Second

// NewClient builds a generated client for the service at baseURL. Its calls carry
// the request ID, the token and the deadline on, are tried again when that's
// safe, and log when they fail.
func NewClient[T any](
	newClient func(connect.HTTPClient, string, ...connect.ClientOption) T, baseURL string, log *slog.Logger,
) T {
	interceptors := []connect.Interceptor{traced(), passRequestID(), bearer()}
	if s := self.Load(); s != nil {
		interceptors = append(interceptors, introduce(s))
	}
	interceptors = append(interceptors, logging{log}, retrying(baseURL), deadline(DefaultTimeout))
	return newClient(httpClient, baseURL, connect.WithInterceptors(interceptors...))
}

// httpClient speaks HTTP/2 without TLS: every call to one copy of a service
// shares a connection, and calls take turns between the copies.
var httpClient = newHTTPClient()

func newHTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Protocols = new(http.Protocols)
	t.Protocols.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: &spread{next: t, lookup: net.DefaultResolver.LookupHost, every: LookupEvery}}
}
