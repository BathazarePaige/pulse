// Command migrate brings a service's database up to date: migrate identity notify
// monitor billing entitlements metering.
package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"syscall"

	billing "github.com/dev-marker/pulse/internal/billing/migrations"
	entitlements "github.com/dev-marker/pulse/internal/entitlements/migrations"
	identity "github.com/dev-marker/pulse/internal/identity/migrations"
	metering "github.com/dev-marker/pulse/internal/metering/migrations"
	monitor "github.com/dev-marker/pulse/internal/monitor/migrations"
	notify "github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/clickhouse"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/postgres"
)

// migrations is every service's schema, compiled into this one binary.
var migrations = map[string]fs.FS{
	"identity":     identity.FS,
	"notify":       notify.FS,
	"monitor":      monitor.FS,
	"billing":      billing.FS,
	"entitlements": entitlements.FS,
}

// analytics is the schema of every service that keeps its data in ClickHouse.
var analytics = map[string]fs.FS{
	"metering": metering.FS,
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run(services []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	for _, service := range services {
		cfg, err := config.Load(service, "", os.Getenv, config.Migrate)
		if err != nil {
			return err
		}
		var applied []string
		if fsys, ok := migrations[service]; ok {
			applied, err = postgres.Migrate(ctx, cfg.MigrateURL, fsys)
		} else if fsys, ok := analytics[service]; ok {
			applied, err = clickhouse.Migrate(ctx, cfg.ClickHouseOwner, fsys)
		} else {
			return fmt.Errorf("no migrations for %q", service)
		}
		for _, name := range applied {
			fmt.Println(service, "applied", name)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", service, err)
		}
		if len(applied) == 0 {
			fmt.Println(service, "is up to date")
		}
	}
	return nil
}
