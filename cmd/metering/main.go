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
	"github.com/dev-marker/pulse/internal/platform/durable"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/redis"
	"github.com/dev-marker/pulse/internal/platform/retention"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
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
	cfg, err := config.Load("metering", ":8085", os.Getenv, config.Self,
		config.Database, config.ClickHouse, config.Redis, config.JWKS, config.NATS, config.Temporal,
		config.Files)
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

	db, err := postgres.Open(ctx, cfg.DatabaseURL, cfg.Service)
	if err != nil {
		return err
	}
	defer db.Close()

	rdb, err := redis.Open(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()

	bus, err := events.Connect(cfg.NATSURL, cfg.Service, log)
	if err != nil {
		return err
	}
	defer bus.Close()

	srv := server.New(log, server.Debug(cfg.DebugAddr), server.Limit(cfg.MaxInFlight),
		server.Drain(cfg.ShutdownDelay))
	srv.Handle(authn.ServiceKeysPath, self.Keys())
	srv.AddCheck("clickhouse", conn.Ping)
	srv.AddCheck("postgres", db.Ping)
	srv.AddCheck("nats", bus.Ping)
	store := metering.NewStore(conn, log)
	meter := events.NewBatcher(bus, "metering-usage", events.Usage, batchSize, batchWait, store.Record, log)
	srv.Go("usage", meter.Run)
	srv.Go("outbox relay", events.NewRelay(db, bus, log).Run)
	quotas := metering.NewQuotas(db, store, rdb, meter, cfg.QuotaEvery, cfg.QuotaCloseAfter, log)
	srv.Go("periods", events.NewConsumer(
		bus, db, "metering-periods", events.Subscriptions, quotas.Period, log).Run)
	srv.Go("allowances", events.NewConsumer(
		bus, db, "metering-allowances", events.EntitlementsChanged, quotas.Allowance, log).Run)
	srv.Go("quotas", quotas.Run)
	// Metering's steps of a tenant's erasure, and of every copy.
	flows, err := durable.Dial(cfg.TemporalAddr, cfg.Service, log)
	if err != nil {
		return err
	}
	defer flows.Close()
	copies, err := files.NewLocal(cfg.FilesDir)
	if err != nil {
		return err
	}
	srv.Go("worker", durable.Worker(flows, "metering", metering.NewSteps(db, store, copies).Register))
	tokens := authn.NewVerifier(authn.NewRemote(cfg.JWKSURL, log)).
		WithStaff(authn.NewRemote(cfg.StaffJWKSURL, log)).
		WithCallers(authn.NewCallers(authn.Published(cfg.URLOf, log)))
	metering.Mount(srv, metering.NewHandler(store, quotas), rpc.HandlerOptions(log, tokens))
	// What metering's policy no longer keeps goes, once an hour, from one copy at a time.
	srv.Go("retention", retention.Run(db, metering.Retention, cfg.RetentionEvery, log))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
