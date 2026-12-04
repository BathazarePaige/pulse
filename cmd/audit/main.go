// Command audit is Pulse's audit service: every organization's trail of who
// did what, as a chain of hashes that we sign now and then.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/dev-marker/pulse/internal/audit"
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
		fmt.Fprintln(os.Stderr, "audit:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("audit", ":8087", os.Getenv, config.Self,
		config.Database, config.NATS, config.JWKS, config.AuditSigning, config.Temporal, config.Files)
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

	// The key that signs checkpoints is configuration, never a row. On a
	// laptop without one, we make one, and its signatures die with the process.
	key := authn.NewKey()
	if cfg.AuditKey != "" {
		if key, err = authn.ParseKey(cfg.AuditKey); err != nil {
			return err
		}
	} else {
		log.Warn("audit: no AUDIT_SIGNING_KEY, so checkpoints are signed with a key that dies with us")
	}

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

	store := audit.NewStore(db, audit.NewSigner(key))
	srv := server.New(log, server.Debug(cfg.DebugAddr), server.Limit(cfg.MaxInFlight),
		server.Drain(cfg.ShutdownDelay))
	srv.Handle(authn.ServiceKeysPath, self.Keys())
	srv.AddCheck("postgres", db.Ping)
	srv.AddCheck("nats", bus.Ping)
	srv.Go("outbox relay", events.NewRelay(db, bus, log).Run)
	// One consumer for every service's entries.
	srv.Go("entries", events.NewConsumer(bus, db, "audit-entries", events.Audit, store.Handle, log).Run)
	jobs := audit.NewJobs(store, log)
	srv.Go("verify", jobs.Verify(cfg.VerifyEvery))
	srv.Go("checkpoints", jobs.Checkpoints(cfg.SignEvery))
	// Audit's steps of a tenant's erasure, and of every copy.
	flows, err := durable.Dial(cfg.TemporalAddr, cfg.Service, log)
	if err != nil {
		return err
	}
	defer flows.Close()
	copies, err := files.NewLocal(cfg.FilesDir)
	if err != nil {
		return err
	}
	srv.Go("worker", durable.Worker(flows, "audit", audit.NewSteps(store, copies).Register))

	tokens := authn.NewVerifier(authn.NewRemote(cfg.JWKSURL, log)).
		WithStaff(authn.NewRemote(cfg.StaffJWKSURL, log)).
		WithCallers(authn.NewCallers(authn.Published(cfg.URLOf, log)))
	opts := rpc.HandlerOptions(log, tokens)
	audit.Mount(srv, audit.NewHandler(store), opts)
	audit.MountStaff(srv, audit.NewStaff(store), opts)
	// What audit's policy no longer keeps goes, once an hour, from one copy at a time.
	srv.Go("retention", retention.Run(db, audit.Retention, cfg.RetentionEvery, log))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
