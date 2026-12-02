// Package durabletest gives integration tests the Compose Temporal.
package durabletest

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"go.temporal.io/sdk/client"

	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/durable"
)

// Dial returns a client for the Temporal that Compose runs. Without Temporal
// it skips the test, and says why.
func Dial(t *testing.T) client.Client {
	t.Helper()
	cfg, err := config.Load("test", "", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	c, err := durable.Dial(cfg.TemporalAddr, "test", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := durable.Ping(c)(ctx); err != nil {
		t.Skip("no Temporal on localhost:7233, make up starts one")
	}
	return c
}
