// Command monitor is Pulse's product: the addresses our customers asked us to
// watch, and the checks we run on them.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/internal/monitor"
	"github.com/dev-marker/pulse/internal/monitor/probe"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/durable"
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/retention"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "monitor:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("monitor", ":8082", os.Getenv, config.Self,
		config.Database, config.JWKS, config.NATS, config.Entitlements, config.Temporal, config.Files)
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

	db, err := postgres.Open(ctx, cfg.DatabaseURL, cfg.Service)
	if err != nil {
		return err
	}
	defer db.Close()

	bus, err := events.Connect(cfg.NATSURL, cfg.Service, log)
	if err != nil {
		return err
	}
	defer bus.Close()

	for _, addr := range cfg.EgressAllow {
		log.Warn("egress: letting through an address that isn't public", "addr", addr.String())
	}
	guard := egress.New(cfg.EgressAllow...)

	flows, err := durable.Dial(cfg.TemporalAddr, cfg.Service, log)
	if err != nil {
		return err
	}
	defer flows.Close()

	srv := server.New(log, server.Debug(cfg.DebugAddr), server.Limit(cfg.MaxInFlight),
		server.Drain(cfg.ShutdownDelay))
	srv.Handle(authn.ServiceKeysPath, self.Keys())
	srv.AddCheck("postgres", db.Ping)
	srv.Go("outbox relay", events.NewRelay(db, bus, log).Run)
	tokens := authn.NewVerifier(authn.NewRemote(cfg.JWKSURL, log)).
		WithStaff(authn.NewRemote(cfg.StaffJWKSURL, log)).
		WithCallers(authn.NewCallers(authn.Published(cfg.URLOf, log)))
	store := monitor.NewStore(db)
	srv.Go("standings", events.NewConsumer(
		bus, db, "monitor-standings", events.Accounts, store.Standing, log).Run)
	srv.Go("allowances", events.NewConsumer(
		bus, db, "monitor-allowances", events.EntitlementsChanged, store.Allowance, log).Run)
	api := rpc.NewClient(entitlementsv1connect.NewEntitlementServiceClient, cfg.EntitlementsURL, log)
	limits := entitled.New(api, log)
	srv.Go("entitlements", limits.Watch(bus))
	monitors := monitor.NewHandler(store, probe.New(guard), limits)
	monitor.Mount(srv, monitors, rpc.HandlerOptions(log, tokens))
	// Monitor's steps of every tenant's life, and its part of every copy.
	copies, err := files.NewLocal(cfg.FilesDir)
	if err != nil {
		return err
	}
	srv.Go("worker", durable.Worker(flows, "monitor", monitor.NewSteps(store, copies).Register))
	// What monitor's policy no longer keeps goes, once an hour, from one copy at a time.
	srv.Go("retention", retention.Run(db, monitor.Retention, cfg.RetentionEvery, log))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
