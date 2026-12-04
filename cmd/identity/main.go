// Command identity is Pulse's identity service: users, organizations, and who may do what.
package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/gen/pulse/notify/v1/notifyv1connect"
	"github.com/dev-marker/pulse/internal/identity"
	"github.com/dev-marker/pulse/internal/identity/password"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/durable"
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/logs"
	"github.com/dev-marker/pulse/internal/platform/postgres"
	"github.com/dev-marker/pulse/internal/platform/redis"
	"github.com/dev-marker/pulse/internal/platform/retention"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "identity:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load("identity", ":8081", os.Getenv, config.Self,
		config.Database, config.JWKS, config.Redis, config.Mail, config.NATS, config.Entitlements,
		config.Notify, config.Temporal, config.Keys, config.Files, config.Links)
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

	flows, err := durable.Dial(cfg.TemporalAddr, cfg.Service, log)
	if err != nil {
		return err
	}
	defer flows.Close()

	srv := server.New(log, server.Debug(cfg.DebugAddr), server.Limit(cfg.MaxInFlight),
		server.Drain(cfg.ShutdownDelay))
	srv.Handle(authn.ServiceKeysPath, self.Keys())
	srv.AddCheck("postgres", db.Ping)
	// No check for NATS: identity serves without it, and the outbox waits.
	srv.Go("outbox relay", events.NewRelay(db, bus, log).Run)
	store := identity.NewPostgresStore(db, keys)
	// Four hashes at once is 256 MiB at most, however many people log in.
	hasher := password.New(password.Default, 4)
	// The emails with secret links in them go through notify, like every other email.
	mailer := rpc.NewClient(notifyv1connect.NewNotificationServiceClient, cfg.NotifyURL, log)
	limits := identity.NewThrottle(rdb, log)
	stash := identity.NewStash(rdb)
	auth := identity.NewAuthHandler(store, hasher, limits, stash, mailer, log, cfg.PublicURL,
		egress.New(cfg.EgressAllow...))
	tokens := authn.NewVerifier(authn.NewRemote(cfg.JWKSURL, log)).
		WithStaff(authn.NewRemote(cfg.StaffJWKSURL, log)).
		WithCallers(authn.NewCallers(authn.Published(cfg.URLOf, log)))
	members := identity.NewMemberHandler(store, mailer, log, cfg.PublicURL)
	roles := identity.NewRoleHandler(store)
	api := rpc.NewClient(entitlementsv1connect.NewEntitlementServiceClient, cfg.EntitlementsURL, log)
	plan := entitled.New(api, log)
	srv.Go("entitlements", plan.Watch(bus))
	sso := identity.NewSSOHandler(auth, cfg.Env == "dev", plan)
	apiKeys := identity.NewAPIKeyHandler(store)
	life := identity.NewLifecycleHandler(store, flows)
	exports := identity.NewExportHandler(store)
	opts := rpc.HandlerOptions(log, tokens)
	identity.Mount(srv, store, members, roles, auth, sso, apiKeys, life, exports, opts)
	identity.MountStaff(srv, identity.NewStaffHandler(store), opts)
	srv.Go("standings", events.NewConsumer(
		bus, db, "identity-standings", events.Accounts, store.Standing, log).Run)
	srv.Go("subscriptions", events.NewConsumer(
		bus, db, "identity-subscriptions", events.SubscriptionCanceled, store.Ended, log).Run)
	// A tenant's life: the workflows start from rows, and run on identity's worker.
	lifetimes := identity.Lifetimes{
		Deadline: cfg.SetupDeadline, Grace: cfg.GracePeriod, Export: cfg.ExportLife,
	}
	srv.Go("starter", identity.NewStarter(store, flows, lifetimes, log).Run)
	// Copies go into the file store, and their links are signed with the gateway's key.
	copies, err := files.NewLocal(cfg.FilesDir)
	if err != nil {
		return err
	}
	key, err := base64.StdEncoding.DecodeString(cfg.LinkKey)
	if err != nil {
		return fmt.Errorf("LINK_SIGNING_KEY: %w", err)
	}
	links := identity.Links{Base: cfg.PublicURL, Key: key}
	srv.Go("worker", durable.Worker(flows, tenancy.Queue, identity.NewSteps(store, copies, links).Register))
	// What identity's policy no longer keeps goes, once an hour, from one copy at a time.
	srv.Go("retention", retention.Run(db, identity.Retention, cfg.RetentionEvery, log))
	return srv.Run(ctx, cfg.HTTPAddr, cfg.ShutdownTimeout)
}
