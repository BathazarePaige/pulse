// Command prober checks Pulse's monitors on their schedule. It's part of the
// monitor service, with the same database: it claims the monitors that are due,
// queues a job for each, and does those jobs. Every copy shares the work.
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
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/flags"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/quota"
	"github.com/dev-marker/pulse/internal/platform/redis"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
)

// checksAtOnce is how many checks one prober runs at the same time. A check
// mostly waits for somebody else's server.
const checksAtOnce = 32

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "prober:", err)
		os.Exit(1)
	}
}

func run() error {
	// The monitor service's settings: its database, its NATS, its guard. Only
	// the health port is the prober's own.
	cfg, err := config.Load("monitor", ":8092", os.Getenv, config.Self,
		config.Database, config.NATS, config.Entitlements, config.Redis)
	if err != nil {
		return err
	}
	log := logs.New(os.Stdout, "prober", cfg.LogLevel)
	cfg.Service = "prober" // monitor's second program, and its telemetry says so
	defer telemetry.Start(cfg, log)()

	// Which of our services this is, proved to every service it calls.
	self, err := authn.ServiceFrom(cfg.Service, cfg.ServiceKey)
	if err != nil {
		return err
	}
	rpc.CallAs(self)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := postgres.Open(ctx, cfg.DatabaseURL, "prober")
	if err != nil {
		return err
	}
	defer db.Close()

	rdb, err := redis.Open(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()

	bus, err := events.Connect(cfg.NATSURL, "prober", log)
	if err != nil {
		return err
	}
	defer bus.Close()

	for _, addr := range cfg.EgressAllow {
		log.Warn("egress: letting through an address that isn't public", "addr", addr.String())
	}
	srv := server.New(log, server.Debug(cfg.DebugAddr), server.Limit(cfg.MaxInFlight),
		server.Drain(cfg.ShutdownDelay))
	srv.Handle(authn.ServiceKeysPath, self.Keys())
	api := rpc.NewClient(entitlementsv1connect.NewFlagServiceClient, cfg.EntitlementsURL, log)
	set := flags.New(api, log)
	srv.Go("flags", set.Run(bus))
	prober := probe.New(egress.New(cfg.EgressAllow...))
	checker := monitor.NewChecker(monitor.NewStore(db), prober, set, quota.New(rdb), log)
	srv.AddCheck("postgres", db.Ping)
	srv.AddCheck("nats", bus.Ping)
	srv.Go("outbox relay", events.NewRelay(db, bus, log).Run)
	work := events.NewWorker(bus, "monitor-checks", events.CheckJob, checksAtOnce, checker.Do, log)
	srv.Go("scheduler", monitor.NewScheduler(db, work, log).Run)
	srv.Go("sweeper", monitor.NewSweeper(db, log).Run)
	srv.Go("shipper", monitor.NewShipper(db, bus, log).Run)
	srv.Go("checks", work.Run)
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
