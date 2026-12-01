package rpc

import (
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"
)

// HandlerOptions is what every Pulse handler is built with: a request ID,
// a log line per call, and a panic turned into an internal error.
func HandlerOptions(log *slog.Logger) connect.HandlerOption {
	return connect.WithHandlerOptions(
		connect.WithInterceptors(requestID(), logging(log)),
		recovered(log),
	)
}

// DefaultTimeout is how long a call to another service may take.
const DefaultTimeout = 2 * time.Second

// NewClient builds a generated client for the service at baseURL. Its calls carry
// the request ID on, give up after DefaultTimeout, and log when they fail.
func NewClient[T any](
	newClient func(connect.HTTPClient, string, ...connect.ClientOption) T, baseURL string, log *slog.Logger,
) T {
	return newClient(httpClient, baseURL,
		connect.WithInterceptors(requestID(), logging(log), deadline(DefaultTimeout)))
}

// httpClient speaks HTTP/2 without TLS, so every call to a service shares one connection.
var httpClient = newHTTPClient()

func newHTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Protocols = new(http.Protocols)
	t.Protocols.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: t}
}
