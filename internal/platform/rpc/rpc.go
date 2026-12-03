package rpc

import (
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"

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
		connect.WithInterceptors(logging{log}, lifetime{}),
		recovered(log),
	)
}

// DefaultTimeout is how long a call to another service may take.
const DefaultTimeout = 2 * time.Second

// NewClient builds a generated client for the service at baseURL. Its calls carry
// the request ID and the token on, give up after DefaultTimeout, and log when they fail.
func NewClient[T any](
	newClient func(connect.HTTPClient, string, ...connect.ClientOption) T, baseURL string, log *slog.Logger,
) T {
	return newClient(httpClient, baseURL,
		connect.WithInterceptors(passRequestID(), bearer(), logging{log}, deadline(DefaultTimeout)))
}

// httpClient speaks HTTP/2 without TLS, so every call to a service shares one connection.
var httpClient = newHTTPClient()

func newHTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Protocols = new(http.Protocols)
	t.Protocols.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: t}
}
