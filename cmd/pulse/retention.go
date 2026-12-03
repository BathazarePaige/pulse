package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/dev-marker/pulse/internal/audit"
	"github.com/dev-marker/pulse/internal/billing"
	"github.com/dev-marker/pulse/internal/entitlements"
	"github.com/dev-marker/pulse/internal/identity"
	"github.com/dev-marker/pulse/internal/metering"
	"github.com/dev-marker/pulse/internal/monitor"
	"github.com/dev-marker/pulse/internal/notify"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/retention"
)

// policies is every service's retention policy: what we tell a customer is
// exactly what the jobs run.
var policies = []retention.Policy{
	identity.Retention, notify.Retention, monitor.Retention, billing.Retention,
	entitlements.Retention, metering.Retention, audit.Retention,
}

// retained prints every service's policy, or only the services named: what
// each one keeps, for how long, and why, and what it keeps on purpose.
func retained(services []string) error {
	for _, p := range policies {
		if len(services) > 0 && !slices.Contains(services, p.Service) {
			continue
		}
		fmt.Println(p.Service)
		for _, r := range p.Rules {
			fmt.Printf("  %-18s %-13s %-9s %s\n", r.Table, r.Column, period(r.Keep), r.Why)
		}
		for _, table := range slices.Sorted(maps.Keys(p.Kept)) {
			fmt.Printf("  %-18s %-23s %s\n", table, "kept", p.Kept[table])
		}
	}
	return nil
}

// period says how long, the way a person would.
func period(d time.Duration) string {
	switch {
	case d == retention.Day:
		return "1 day"
	case d%retention.Day == 0:
		return fmt.Sprintf("%d days", d/retention.Day)
	}
	return fmt.Sprintf("%.0f hours", d.Hours())
}

// prune runs one service's retention job once, now, the way the service
// runs it every hour, or only its rules for the tables named, and says what
// it removed, and how long that took.
func prune(ctx context.Context, service string, tables []string) error {
	for _, p := range policies {
		if p.Service != service {
			continue
		}
		if len(tables) > 0 {
			p.Rules = slices.DeleteFunc(slices.Clone(p.Rules), func(r retention.Rule) bool {
				return !slices.Contains(tables, r.Table)
			})
		}
		cfg, err := config.Load(service, "", os.Getenv)
		if err != nil {
			return err
		}
		db, err := postgres.Open(ctx, cfg.DatabaseURL, "pulse")
		if err != nil {
			return err
		}
		defer db.Close()
		start := time.Now()
		removed, mine, err := retention.Prune(ctx, db, p)
		if !mine && err == nil {
			return errors.New("another copy is pruning right now")
		}
		for _, table := range slices.Sorted(maps.Keys(removed)) {
			fmt.Printf("%-18s %9d rows\n", table, removed[table])
		}
		fmt.Printf("in %s\n", time.Since(start).Round(time.Millisecond))
		return err
	}
	return fmt.Errorf("no service is called %s", service)
}
