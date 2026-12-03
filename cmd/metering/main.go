// Command metering counts what each organization uses. It reads every
// service's usage events, stores each one once in ClickHouse, and answers
// what an organization has used.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dev-marker/pulse/internal/metering"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/clickhouse"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/server"
)

// A batch is as many usage events as arrive in a second, and at most batchSize.
const (
	batchSize = 1000
	batchWait = time.Second
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "metering:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("metering", ":8085", os.Getenv, config.ClickHouse, config.JWKS, config.NATS)
	if err != nil {
		return err
	}
	log := logs.New(os.Stdout, cfg.Service, cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	conn, err := clickhouse.Open(ctx, cfg.ClickHouseURL)
	if err != nil {
		return err
	}
	defer conn.Close()

	bus, err := events.Connect(cfg.NATSURL, cfg.Service, log)
	if err != nil {
		return err
	}
	defer bus.Close()

	srv := server.New(log)
	srv.AddCheck("clickhouse", conn.Ping)
	srv.AddCheck("nats", bus.Ping)
	store := metering.NewStore(conn, log)
	srv.Go("usage", events.NewBatcher(
		bus, "metering-usage", events.Usage, batchSize, batchWait, store.Record, log).Run)
	tokens := authn.NewVerifier(authn.NewRemote(cfg.JWKSURL, log))
	metering.Mount(srv, metering.NewHandler(store), rpc.HandlerOptions(log, tokens))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
