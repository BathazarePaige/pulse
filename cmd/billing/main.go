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
	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/durable"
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
		fmt.Fprintln(os.Stderr, "billing:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("billing", ":8083", os.Getenv, config.Self,
		config.Database, config.JWKS, config.NATS, config.Temporal, config.Payments, config.Files)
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

	flows, err := durable.Dial(cfg.TemporalAddr, cfg.Service, log)
	if err != nil {
		return err
	}
	defer flows.Close()

	srv := server.New(log, server.Debug(cfg.DebugAddr), server.Limit(cfg.MaxInFlight),
		server.Drain(cfg.ShutdownDelay))
	srv.Handle(authn.ServiceKeysPath, self.Keys())
	srv.AddCheck("postgres", db.Ping)
	srv.AddCheck("nats", bus.Ping)
	srv.AddCheck("temporal", durable.Ping(flows))
	store := billing.NewStore(db, cfg.TrialLength, cfg.PeriodLength)
	provider := pay.NewPayfake(cfg.PaymentsURL, cfg.PaymentsKey)
	workflows := billing.NewWorkflows(flows)
	srv.Go("outbox relay", events.NewRelay(db, bus, log).Run)
	srv.Go("workflows", events.NewConsumer(
		bus, db, "billing-workflows", events.Subscriptions, workflows.Tell, log).Run)
	srv.Go("payments", events.NewConsumer(
		bus, db, "billing-payments", events.Invoices, workflows.Paid, log).Run)
	srv.Go("methods", events.NewConsumer(
		bus, db, "billing-methods", events.MethodAttached, workflows.Attached, log).Run)
	srv.Go("usage", events.NewConsumer(
		bus, db, "billing-usage", events.PeriodClosed, workflows.Usage(store), log).Run)
	schedule := billing.Schedule{Retries: cfg.Retries, Grace: cfg.Grace, GiveUp: cfg.GiveUp}
	copies, err := files.NewLocal(cfg.FilesDir)
	if err != nil {
		return err
	}
	srv.Go("worker", billing.RunWorker(flows, store, provider, schedule, copies))
	tokens := authn.NewVerifier(authn.NewRemote(cfg.JWKSURL, log)).
		WithStaff(authn.NewRemote(cfg.StaffJWKSURL, log)).
		WithCallers(authn.NewCallers(authn.Published(cfg.URLOf, log)))
	handler := billing.NewHandler(store, provider, cfg.WebhookSecret)
	opts := rpc.HandlerOptions(log, tokens)
	billing.Mount(srv, handler, opts)
	billing.MountStaff(srv, billing.NewStaffHandler(store), opts)
	// What billing's policy no longer keeps goes, once an hour, from one copy at a time.
	srv.Go("retention", retention.Run(db, billing.Retention, cfg.RetentionEvery, log))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
