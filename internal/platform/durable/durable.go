// Package durable connects a service to Temporal, the server that keeps its
// durable workflows: their histories, their timers and their task queues.
package durable

import (
	"context"
	"log/slog"

	"go.temporal.io/sdk/client"
	tlog "go.temporal.io/sdk/log"
)

// Dial returns a client for the Temporal server at addr. Like NATS, it doesn't
// wait for the server, so a service can start while Temporal is away. The
// service's name is its identity in every history it writes.
func Dial(addr, service string, log *slog.Logger) (client.Client, error) {
	return client.NewLazyClient(client.Options{
		HostPort:  addr,
		Namespace: "default",
		Identity:  service,
		Logger:    tlog.NewStructuredLogger(log),
	})
}

// Ping returns an error while Temporal can't be reached.
func Ping(c client.Client) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		_, err := c.CheckHealth(ctx, &client.CheckHealthRequest{})
		return err
	}
}
