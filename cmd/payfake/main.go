// Command payfake is a payment provider for a laptop, on port 8090. It's a prop
// that stands in for the company that holds the money: see internal/payfake.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/dev-marker/pulse/internal/payfake"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/server"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "payfake:", err)
		os.Exit(1)
	}
}

func run() error {
	log := logs.New(os.Stdout, "payfake", 0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// What a real provider would show you in its dashboard: our secret API key,
	// where our webhook is, and the secret it signs with. On a laptop, all fake.
	provider := payfake.New(
		or(os.Getenv("PAYFAKE_API_KEY"), "sk_test_payfake"),
		or(os.Getenv("PAYFAKE_WEBHOOK_SECRET"), "whsec_payfake_dev"),
		or(os.Getenv("PAYFAKE_WEBHOOK_URL"), "http://localhost:8080/v1/webhooks/payfake"),
		log,
	)
	// Addresses at these domains get no customer: our fraud rules, played on a laptop.
	if refuse := os.Getenv("PAYFAKE_REFUSE"); refuse != "" {
		provider.Refuse(strings.Split(refuse, ",")...)
	}
	srv := server.New(log)
	srv.Handle("/v1/", provider.Handler())
	return srv.Run(ctx, or(os.Getenv("HTTP_ADDR"), ":8090"), 5*time.Second)
}

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
