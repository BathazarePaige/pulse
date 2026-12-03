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
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/server"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "notify:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("notify", ":8086", os.Getenv, config.Database, config.NATS, config.Mail)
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

	srv := server.New(log)
	srv.AddCheck("postgres", db.Ping)
	srv.AddCheck("nats", bus.Ping)
	srv.Go("outbox relay", events.NewRelay(db, bus, log).Run)

	mailer := notify.NewSMTPMailer(cfg.SMTPAddr, cfg.MailFrom)
	welcome := notify.NewWelcome(mailer)
	srv.Go("welcome consumer", events.NewConsumer(
		bus, db, "notify-welcome", events.OrganizationCreated, welcome.Handle, log).Run)
	srv.Go("contacts", events.NewConsumer(
		bus, db, "notify-contacts", events.OrganizationCreated, notify.SaveContact, log).Run)
	billing := notify.NewBilling(mailer)
	srv.Go("dunning", events.NewConsumer(
		bus, db, "notify-dunning", events.AttemptFailed, billing.Handle, log).Run)
	srv.Go("accounts", events.NewConsumer(
		bus, db, "notify-accounts", events.Accounts, billing.Handle, log).Run)
	srv.Go("quotas", events.NewConsumer(
		bus, db, "notify-quotas", events.QuotaReached, billing.Handle, log).Run)
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
