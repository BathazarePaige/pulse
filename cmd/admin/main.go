// Command admin is the service only Pulse's own staff can reach: they sign in
// through the company's identity provider, and every customer's data they see
// or change goes through the service that owns it.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dev-marker/pulse/gen/pulse/audit/v1/auditv1connect"
	"github.com/dev-marker/pulse/gen/pulse/billing/v1/billingv1connect"
	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/admin"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "admin:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("admin", ":8089", os.Getenv, config.Self,
		config.Database, config.StaffSigning, config.StaffSSO, config.Identity, config.Billing,
		config.Entitlements, config.Audit, config.Monitor)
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

	// admin's own key: only admin signs staff tokens, and only staff tokens
	// carry a staff permission.
	key := authn.NewKey()
	if cfg.StaffKey != "" {
		if key, err = authn.ParseKey(cfg.StaffKey); err != nil {
			return fmt.Errorf("STAFF_SIGNING_KEY: %w", err)
		}
	} else {
		log.Warn("admin: no STAFF_SIGNING_KEY, so staff tokens are signed with a key that dies with us")
	}

	db, err := postgres.Open(ctx, cfg.DatabaseURL, cfg.Service)
	if err != nil {
		return err
	}
	defer db.Close()

	store := admin.NewStore(db)
	login := admin.NewLogin(cfg.StaffIssuer, cfg.StaffClientID, cfg.StaffSecret, cfg.AdminURL, store, log)
	plans := cfg.EntitlementsURL
	clients := admin.Clients{
		Identity:     rpc.NewClient(identityv1connect.NewStaffServiceClient, cfg.IdentityURL, log),
		Billing:      rpc.NewClient(billingv1connect.NewStaffServiceClient, cfg.BillingURL, log),
		Audit:        rpc.NewClient(auditv1connect.NewStaffServiceClient, cfg.AuditURL, log),
		Entitlements: rpc.NewClient(entitlementsv1connect.NewEntitlementServiceClient, plans, log),
		Flags:        rpc.NewClient(entitlementsv1connect.NewFlagServiceClient, plans, log),
		Services: map[string]string{
			"identity": cfg.IdentityURL, "monitor": cfg.MonitorURL, "billing": cfg.BillingURL,
			"audit": cfg.AuditURL, "entitlements": cfg.EntitlementsURL,
		},
	}
	api := admin.NewServer(store, authn.NewStaffSigner(key), login, clients, log)

	srv := server.New(log, server.Debug(cfg.DebugAddr), server.Limit(cfg.MaxInFlight),
		server.Drain(cfg.ShutdownDelay))
	srv.Handle(authn.ServiceKeysPath, self.Keys())
	srv.AddCheck("postgres", db.Ping)
	srv.Handle("/", api.Handler())
	srv.Go("accesses", api.Ender(5*time.Second))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
