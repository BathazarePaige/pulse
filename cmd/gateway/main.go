// Command gateway is Pulse's only public door: it speaks REST to the world,
// and ConnectRPC to the services behind it.
package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/dev-marker/pulse/gen/pulse/analytics/v1/analyticsv1connect"
	"github.com/dev-marker/pulse/gen/pulse/audit/v1/auditv1connect"
	"github.com/dev-marker/pulse/gen/pulse/billing/v1/billingv1connect"
	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/gen/pulse/metering/v1/meteringv1connect"
	"github.com/dev-marker/pulse/gen/pulse/monitor/v1/monitorv1connect"
	"github.com/dev-marker/pulse/gen/pulse/notify/v1/notifyv1connect"
	"github.com/dev-marker/pulse/gen/pulse/webhooks/v1/webhooksv1connect"
	"github.com/dev-marker/pulse/internal/gateway"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/ratelimit"
	"github.com/dev-marker/pulse/internal/platform/redis"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gateway:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("gateway", ":8080", os.Getenv, config.Self,
		config.Identity, config.Monitor, config.Billing, config.Signing, config.Entitlements,
		config.Metering, config.Notify, config.Audit, config.Analytics, config.Redis, config.NATS,
		config.Files, config.Links)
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

	auth := rpc.NewClient(identityv1connect.NewAuthServiceClient, cfg.IdentityURL, log)
	members := rpc.NewClient(identityv1connect.NewMemberServiceClient, cfg.IdentityURL, log)
	roles := rpc.NewClient(identityv1connect.NewRoleServiceClient, cfg.IdentityURL, log)
	sso := rpc.NewClient(identityv1connect.NewSSOServiceClient, cfg.IdentityURL, log)
	monitors := rpc.NewClient(monitorv1connect.NewMonitorServiceClient, cfg.MonitorURL, log)
	billing := rpc.NewClient(billingv1connect.NewBillingServiceClient, cfg.BillingURL, log)
	plans := rpc.NewClient(entitlementsv1connect.NewEntitlementServiceClient, cfg.EntitlementsURL, log)
	usage := rpc.NewClient(meteringv1connect.NewMeteringServiceClient, cfg.MeteringURL, log)
	notifications := rpc.NewClient(notifyv1connect.NewNotificationServiceClient, cfg.NotifyURL, log)
	webhooks := rpc.NewClient(webhooksv1connect.NewWebhookServiceClient, cfg.NotifyURL, log)
	keys := rpc.NewClient(identityv1connect.NewAPIKeyServiceClient, cfg.IdentityURL, log)
	life := rpc.NewClient(identityv1connect.NewLifecycleServiceClient, cfg.IdentityURL, log)
	trails := rpc.NewClient(auditv1connect.NewAuditServiceClient, cfg.AuditURL, log)
	reports := rpc.NewClient(analyticsv1connect.NewAnalyticsServiceClient, cfg.AnalyticsURL, log)
	exports := rpc.NewClient(identityv1connect.NewExportServiceClient, cfg.IdentityURL, log)

	// Customers' copies are read from the file store, through links signed with this key.
	copies, err := files.NewLocal(cfg.FilesDir)
	if err != nil {
		return err
	}
	linkKey, err := base64.StdEncoding.DecodeString(cfg.LinkKey)
	if err != nil {
		return fmt.Errorf("LINK_SIGNING_KEY: %w", err)
	}

	// On a laptop the gateway makes itself a new key at every start. In prod it's a secret.
	key := authn.NewKey()
	if cfg.SigningKey != "" {
		if key, err = authn.ParseKey(cfg.SigningKey); err != nil {
			return err
		}
	}
	tokens := authn.NewSigner(key)

	// Every copy of the gateway takes from the same buckets, in Redis. What a
	// plan allows comes from entitlements, and is forgotten the moment it changes.
	rdb, err := redis.Open(ctx, cfg.RedisURL, ratelimit.Quick)
	if err != nil {
		return err
	}
	defer rdb.Close()
	bus, err := events.Connect(cfg.NATSURL, cfg.Service, log)
	if err != nil {
		return err
	}
	defer bus.Close()
	allowed := entitled.New(plans, log)

	srv := server.New(log, server.Debug(cfg.DebugAddr), server.Limit(cfg.MaxInFlight),
		server.Drain(cfg.ShutdownDelay))
	srv.Handle(authn.ServiceKeysPath, self.Keys())
	srv.Handle("GET "+authn.JWKSPath, tokens.Keys())
	srv.Go("entitlements", allowed.Watch(bus))
	api := gateway.New(log, tokens, gateway.Clients{
		Auth: auth, Members: members, Roles: roles, SSO: sso, Keys: keys, Monitors: monitors,
		Billing: billing, Plans: plans, Usage: usage, Notifications: notifications, Webhooks: webhooks,
		Lifecycle: life, Audit: trails, Reports: reports, Limits: ratelimit.NewRedis(rdb), Allowed: allowed,
		Exports: exports, Files: copies, LinkKey: linkKey,
	}, cfg.Env == "prod").Behind(cfg.TrustedProxies).Within(cfg.RequestTimeout)
	srv.Go("api keys", api.Watch(bus))
	srv.Handle("/v1/", api.Handler())
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
