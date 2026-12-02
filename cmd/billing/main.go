// Command billing decides what every organization pays for: the plans we
// sell, and a subscription for each organization.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/dev-marker/pulse/internal/billing"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/durable"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/server"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "billing:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("billing", ":8083", os.Getenv,
		config.Database, config.JWKS, config.NATS, config.Temporal)
	if err != nil {
		return err
	}
	log := logs.New(os.Stdout, cfg.Service, cfg.LogLevel)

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

	flows, err := durable.Dial(cfg.TemporalAddr, cfg.Service, log)
	if err != nil {
		return err
	}
	defer flows.Close()

	srv := server.New(log)
	srv.AddCheck("postgres", db.Ping)
	srv.AddCheck("nats", bus.Ping)
	srv.AddCheck("temporal", durable.Ping(flows))
	store := billing.NewStore(db, cfg.TrialLength)
	srv.Go("outbox relay", events.NewRelay(db, bus, log).Run)
	srv.Go("trials", events.NewConsumer(
		bus, db, "billing-trials", events.OrganizationCreated, store.StartTrial, log).Run)
	srv.Go("workflows", events.NewConsumer(
		bus, db, "billing-workflows", events.Subscriptions, billing.NewWorkflows(flows).Tell, log).Run)
	srv.Go("worker", billing.RunWorker(flows, store))
	tokens := authn.NewVerifier(authn.NewRemote(cfg.JWKSURL, log))
	billing.Mount(srv, billing.NewHandler(store), rpc.HandlerOptions(log, tokens))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
