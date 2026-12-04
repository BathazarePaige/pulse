// Package natstest gives integration tests the Compose NATS.
package natstest

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Connect returns a Bus on the NATS that Compose runs. Without NATS it skips
// the test, and says why.
func Connect(t *testing.T) *events.Bus {
	t.Helper()
	cfg, err := config.Load("pulse", "", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	bus, err := events.Connect(cfg.NATSURL, "test", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bus.Close)
	// Connect doesn't wait for NATS, so a ping is how we find out.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := bus.Ping(ctx); err != nil {
		t.Skip("no NATS on localhost:4222, make up starts one")
	}
	return bus
}
