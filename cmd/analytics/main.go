// Command analytics answers what an organization's checks add up to. It
// stores every batch of checks monitor ships, once, in ClickHouse, and serves
// reports from the rollups ClickHouse makes as they arrive.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/internal/analytics"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/clickhouse"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/durable"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/server"
)

// Every message is a batch already: up to ten of them are stored at a time.
const (
	batches   = 10
	batchWait = time.Second
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "analytics:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("analytics", ":8088", os.Getenv,
		config.ClickHouse, config.JWKS, config.NATS, config.Entitlements, config.Temporal, config.Files)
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
	store := analytics.NewStore(conn, log)
	checks := events.NewBatcher(bus, "analytics-checks", events.ChecksRecorded, batches, batchWait,
		store.Record, log)
	srv.Go("checks", checks.Run)
	// Analytics' steps of a tenant's erasure, and of every copy.
	flows, err := durable.Dial(cfg.TemporalAddr, cfg.Service, log)
	if err != nil {
		return err
	}
	defer flows.Close()
	copies, err := files.NewLocal(cfg.FilesDir)
	if err != nil {
		return err
	}
	srv.Go("worker", durable.Worker(flows, "analytics", analytics.NewSteps(store, copies).Register))
	api := rpc.NewClient(entitlementsv1connect.NewEntitlementServiceClient, cfg.EntitlementsURL, log)
	limits := entitled.New(api, log)
	srv.Go("entitlements", limits.Watch(bus))
	tokens := authn.NewVerifier(authn.NewRemote(cfg.JWKSURL, log))
	analytics.Mount(srv, analytics.NewHandler(store, limits), rpc.HandlerOptions(log, tokens))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
