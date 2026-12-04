// Command migrate brings a service's database up to date: migrate identity notify
// monitor billing entitlements metering audit analytics.
package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"syscall"

	admin "github.com/dev-marker/pulse/internal/admin/migrations"
	analyticsch "github.com/dev-marker/pulse/internal/analytics/migrations"
	audit "github.com/dev-marker/pulse/internal/audit/migrations"
	billing "github.com/dev-marker/pulse/internal/billing/migrations"
	entitlements "github.com/dev-marker/pulse/internal/entitlements/migrations"
	identity "github.com/dev-marker/pulse/internal/identity/migrations"
	metering "github.com/dev-marker/pulse/internal/metering/migrations"
	meteringpg "github.com/dev-marker/pulse/internal/metering/pgmigrations"
	monitor "github.com/dev-marker/pulse/internal/monitor/migrations"
	notify "github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/clickhouse"
	"github.com/dev-marker/pulse/internal/platform/config"
	keys "github.com/dev-marker/pulse/internal/platform/crypt/migrations"
	"github.com/dev-marker/pulse/internal/platform/postgres"
)

// migrations is every service's schema, compiled into this one binary.
var migrations = map[string]fs.FS{
	"identity":     identity.FS,
	"notify":       notify.FS,
	"monitor":      monitor.FS,
	"billing":      billing.FS,
	"entitlements": entitlements.FS,
	"metering":     meteringpg.FS,
	"audit":        audit.FS,
	"admin":        admin.FS,
	// The keys databases of the services that seal secrets: one schema for both.
	"identity_keys": keys.FS,
	"notify_keys":   keys.FS,
}

// analytics is the schema of every service that keeps its data in ClickHouse.
var analytics = map[string]fs.FS{
	"metering":  metering.FS,
	"analytics": analyticsch.FS,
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
		pg, inPostgres := migrations[service]
		ch, inClickHouse := analytics[service]
		if !inPostgres && !inClickHouse {
			return fmt.Errorf("no migrations for %q", service)
		}
		// A service can keep tables in both stores: Postgres goes first.
		var applied []string
		if inPostgres {
			applied, err = postgres.Migrate(ctx, cfg.MigrateURL, pg)
		}
		if inClickHouse && err == nil {
			var more []string
			more, err = clickhouse.Migrate(ctx, cfg.ClickHouseOwner, ch)
			applied = append(applied, more...)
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
