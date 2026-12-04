// Command notify is Pulse's notification service: it listens for events, and
// tells people about them.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/dev-marker/pulse/internal/notify"
	"github.com/dev-marker/pulse/internal/notify/hooks"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/durable"
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/retention"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
	"go.temporal.io/sdk/worker"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "notify:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("notify", ":8086", os.Getenv, config.Self,
		config.Database, config.NATS, config.Mail, config.JWKS, config.Temporal, config.Keys, config.Files)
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

	// The keeper holds the root keys, and the keys database the wrapped data keys.
	keeper, err := crypt.NewLocal(cfg.RootKeys)
	if err != nil {
		return err
	}
	keysDB, err := postgres.Open(ctx, cfg.KeysURL, cfg.Service+"-keys")
	if err != nil {
		return err
	}
	defer keysDB.Close()
	keys := crypt.NewKeys(keysDB, keeper, cfg.Service)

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
	srv.Go("outbox relay", events.NewRelay(db, bus, log).Run)

	srv.Go("members", events.NewConsumer(
		bus, db, "notify-members", events.Members, notify.Member, log).Run)
	srv.Go("uptime", events.NewConsumer(
		bus, db, "notify-uptime", events.MonitorAlerts, notify.Uptime, log).Run)
	srv.Go("dunning", events.NewConsumer(
		bus, db, "notify-dunning", events.AttemptFailed, notify.Money, log).Run)
	srv.Go("accounts", events.NewConsumer(
		bus, db, "notify-accounts", events.Accounts, notify.Money, log).Run)
	srv.Go("staff", events.NewConsumer(bus, db, "notify-staff", events.Access, notify.Access, log).Run)
	srv.Go("quotas", events.NewConsumer(
		bus, db, "notify-quotas", events.QuotaReached, notify.Money, log).Run)
	srv.Go("sender", notify.NewSender(db, notify.NewSMTPMailer(cfg.SMTPAddr, cfg.MailFrom), log).Run)
	hub := notify.NewHub()
	srv.Go("hub", hub.Run(bus))

	srv.Go("webhooks", events.NewConsumer(
		bus, db, "notify-webhooks", events.MonitorAlerts, hooks.Handle, log).Run)
	srv.Go("webhook quotas", events.NewConsumer(
		bus, db, "notify-webhook-quotas", events.QuotaReached, hooks.Handle, log).Run)
	for _, addr := range cfg.EgressAllow {
		log.Warn("egress: letting through an address that isn't public", "addr", addr.String())
	}
	plan := hooks.Schedule{Retries: cfg.WebhookRetries, Disable: cfg.WebhookDisable}
	sender := hooks.NewSender(db, keys, egress.New(cfg.EgressAllow...), plan, log)
	srv.Go("webhook sender", sender.Run)

	tokens := authn.NewVerifier(authn.NewRemote(cfg.JWKSURL, log)).
		WithStaff(authn.NewRemote(cfg.StaffJWKSURL, log)).
		WithCallers(authn.NewCallers(authn.Published(cfg.URLOf, log)))
	opts := rpc.HandlerOptions(log, tokens)
	notify.Mount(srv, notify.NewHandler(db, hub), opts)
	// Notify's steps of every tenant's life, and its part of every copy.
	copies, err := files.NewLocal(cfg.FilesDir)
	if err != nil {
		return err
	}
	steps, hookSteps := notify.NewSteps(db, copies).WithStaff(cfg.StaffEmail), hooks.NewSteps(db, keys)
	srv.Go("worker", durable.Worker(flows, "notify", func(w worker.Registry) {
		steps.Register(w)
		hookSteps.Register(w)
	}))
	hooks.Mount(srv, hooks.NewHandler(db, keys, cfg.Env == "dev", cfg.WebhookOverlap), opts)
	// What notify's policy no longer keeps goes, once an hour, from one copy at a time.
	srv.Go("retention", retention.Run(db, notify.Retention, cfg.RetentionEvery, log))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
