// Command analytics answers what an organization's checks add up to. It
// stores every batch of checks monitor ships, once, in ClickHouse, and serves
// reports from the rollups ClickHouse makes as they arrive.
package main

import (
	"context"
	"encoding/base64"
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
	"github.com/dev-marker/pulse/internal/platform/telemetry"
)

// Every message is a batch already: up to ten of them are stored at a time.
const (
	batches   = 10
	batchWait = time.Second
	// How long the link to a week's CSV works: until the next two have come.
	reportLife = 14 * 24 * time.Hour
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "analytics:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("analytics", ":8088", os.Getenv, config.Self,
		config.ClickHouse, config.JWKS, config.NATS, config.Entitlements, config.Temporal, config.Files,
		config.Links)
	if err != nil {
		return err
	}
	log := logs.New(os.Stdout, cfg.Service, cfg.LogLevel)
	defer telemetry.Start(cfg, log)()

	// Which of our services this is, proved to every service it calls.
	self, err := authn.ServiceFrom(cfg.Service, cfg.ServiceKey)
	if err != nil {
		return err
	}
	rpc.CallAs(self)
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

	srv := server.New(log, server.Debug(cfg.DebugAddr), server.Limit(cfg.MaxInFlight),
		server.Drain(cfg.ShutdownDelay))
	srv.Handle(authn.ServiceKeysPath, self.Keys())
	srv.AddCheck("clickhouse", conn.Ping)
	srv.AddCheck("nats", bus.Ping)
	store := analytics.NewStore(conn, log)
	checks := events.NewBatcher(bus, "analytics-checks", events.ChecksRecorded, batches, batchWait,
		store.Record, log)
	srv.Go("checks", checks.Run)
	// Every change to every subscription, kept for good, and where each stood
	// when billing was asked: two subjects, one table.
	for name, subject := range map[string]string{
		"analytics-subscriptions": events.Subscriptions, "analytics-standing": events.Standing,
	} {
		srv.Go(name, events.NewBatcher(bus, name, subject, 100, batchWait, store.Changes, log).Run)
	}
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
	key, err := base64.StdEncoding.DecodeString(cfg.LinkKey)
	if err != nil {
		return fmt.Errorf("LINK_SIGNING_KEY: %w", err)
	}
	links := analytics.Links{Base: cfg.PublicURL, Key: key, Life: reportLife}
	steps := analytics.NewSteps(store, copies, links)
	srv.Go("worker", durable.Worker(flows, analytics.Queue, steps.Register))
	// The reports that go out on their own, every Monday.
	if err := analytics.Schedule(ctx, flows); err != nil {
		return err
	}
	// And when each of them last went out, for the alert that says one didn't.
	// Telemetry never stops a service: without it, we say so and carry on.
	if err := analytics.Watch(flows); err != nil {
		log.Warn("schedules: not watched", "err", err)
	}
	api := rpc.NewClient(entitlementsv1connect.NewEntitlementServiceClient, cfg.EntitlementsURL, log)
	limits := entitled.New(api, log)
	srv.Go("entitlements", limits.Watch(bus))
	tokens := authn.NewVerifier(authn.NewRemote(cfg.JWKSURL, log)).
		WithStaff(authn.NewRemote(cfg.StaffJWKSURL, log)).
		WithCallers(authn.NewCallers(authn.Published(cfg.URLOf, log)))
	analytics.Mount(srv, analytics.NewHandler(store, limits), rpc.HandlerOptions(log, tokens))
	analytics.MountStaff(srv, analytics.NewStaff(store), rpc.HandlerOptions(log, tokens))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
