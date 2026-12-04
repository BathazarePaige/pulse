// Package config reads a service's settings from its environment, once, at startup.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Config is everything a Pulse service reads from its environment.
type Config struct {
	Service         string // identity, monitor, billing
	Env             string // dev or prod
	HTTPAddr        string
	DatabaseURL     string
	MigrateURL      string
	IdentityURL     string
	MonitorURL      string
	BillingURL      string
	EntitlementsURL string
	MeteringURL     string
	NotifyURL       string
	AuditURL        string
	AnalyticsURL    string
	ClickHouseURL   string // the analytics store, as the service's own user
	ClickHouseOwner string // the same store, as the user that owns the tables
	SigningKey      string // the gateway's private key, for internal tokens
	AuditKey        string // audit's private key, for the checkpoints it signs
	JWKSURL         string // where the gateway publishes the public half
	StaffJWKSURL    string // where admin publishes the keys it signs staff tokens with
	StaffKey        string // admin's private key, for staff tokens
	StaffIssuer     string // admin: Pulse's own identity provider, where staff sign in
	StaffClientID   string // admin: who it is, to that provider
	StaffSecret     string // admin: and the secret that proves it
	AdminURL        string // where staff reach admin: its sign-in comes back here
	RedisURL        string
	NATSURL         string // where services tell each other what happened
	TemporalAddr    string // where durable workflows live, as host:port
	PaymentsURL     string // the payment provider's API
	PaymentsKey     string // our secret key at the provider
	WebhookSecret   string // what the provider signs its webhooks with
	SMTPAddr        string // the mail server, as host:port
	MailFrom        string // the address our email comes from
	PublicURL       string // where the world reaches the gateway: links in emails start with it
	StaffEmail      string // notify: where Pulse's own numbers go, every Monday
	LogLevel        slog.Level
	ShutdownTimeout time.Duration
	ShutdownDelay   time.Duration     // how long a stopping service keeps serving, before it drains
	TrialLength     time.Duration     // billing: how long a new organization's trial lasts
	PeriodLength    time.Duration     // billing: a period's length, when it isn't its price's interval
	QuotaEvery      time.Duration     // metering: how often quota counters are checked against the meter
	QuotaCloseAfter time.Duration     // metering: how long an ended period waits for late usage
	Retries         []time.Duration   // billing: after a failed payment, how long until each next try
	Grace           time.Duration     // billing: from a failed payment until the organization is suspended
	GiveUp          time.Duration     // billing: from the suspension until the invoice is written off
	EgressAllow     []netip.AddrPort  // dev only: what the egress guard lets through anyway
	WebhookRetries  []time.Duration   // notify: after a failed webhook, how long until each next try
	WebhookDisable  time.Duration     // notify: failing this long without a success turns an endpoint off
	WebhookOverlap  time.Duration     // notify: how long the old secret still signs after a rotation
	TrustedProxies  []netip.Prefix    // gateway: the proxies whose X-Forwarded-For it believes
	SetupDeadline   time.Duration     // identity: how long each step of a new organization's setup may take
	GracePeriod     time.Duration     // identity: how long a closed organization is kept, to be brought back
	VerifyEvery     time.Duration     // audit: how often every trail is walked and checked
	SignEvery       time.Duration     // audit: how often every trail's newest entry is signed
	KeysURL         string            // the service's data keys, in a database of their own
	ServiceKey      string            // the service's own signing key, the same in every copy
	services        map[string]string // where each of our services answers, by name
	RootKeys        string            // the local keeper's root keys: "r2:<base64>,r1:<base64>"
	FilesDir        string            // where the file store keeps its files: a folder, on a laptop
	LinkKey         string            // what signs the links to a customer's copy: base64
	ExportLife      time.Duration     // identity: how long the link to a customer's copy works
	RetentionEvery  time.Duration     // how often a service deletes what it no longer keeps
	TelemetryURL    string            // the collector that takes our traces, metrics and logs: none, none sent
	TraceRatio      float64           // the share of new traces we keep, from 0 to 1
	DebugAddr       string            // where Go's profiles are served, never the public port: none, none
	RequestTimeout  time.Duration     // gateway: how long a request may take, from the door to its answer
	MaxInFlight     int               // the most requests a service serves at once: 0, no limit
	Instance        string            // which copy of the service this is: in a cluster, the pod's name
}

// A Need is something a service can't start without in prod.
type Need int

const (
	Database Need = iota // its own Postgres database
	Migrate              // the same database, as the role that owns its tables
	Identity             // the identity service
	Monitor              // the monitor service
	Billing              // the billing service
	Signing              // the private key that signs internal tokens
	JWKS                 // the gateway's public keys, to check those tokens
	Redis                // counters that every copy of a service shares
	Mail                 // a mail server, a sender, and the public address for links
	NATS                 // the event stream between services
	Temporal             // the server that keeps durable workflows
	Payments             // the payment provider: where it is, our key, and its webhook secret

	Entitlements // the entitlements service: what each organization may do
	Metering     // the metering service: what each organization has used
	Notify       // the notify service: who hears what, and how
	ClickHouse   // the analytics store
	Audit        // the audit service: every organization's trail
	AuditSigning // the private key that signs the trails' checkpoints
	Keys         // a keys database, and the keeper's root keys
	Files        // the file store
	Links        // the key that signs download links
	Analytics    // the analytics service: reports on checks
	StaffSigning // the private key that signs staff tokens
	StaffSSO     // Pulse's own identity provider, for staff to sign in
	Self         // the service's own key, that proves to the others which service it is
)

// Load reads one service's config through getenv. On a laptop everything has a default,
// and in prod what the service needs must be set.
func Load(service, addr string, getenv func(string) string, needs ...Need) (Config, error) {
	c := Config{
		Service:     service,
		Env:         or(getenv("PULSE_ENV"), "dev"),
		HTTPAddr:    or(getenv("HTTP_ADDR"), addr),
		DatabaseURL: getenv("DATABASE_URL"),
		MigrateURL:  getenv("MIGRATE_URL"),
		IdentityURL: getenv("IDENTITY_URL"),
		MonitorURL:  getenv("MONITOR_URL"),
		BillingURL:  getenv("BILLING_URL"),
		SigningKey:  getenv("TOKEN_SIGNING_KEY"),
		JWKSURL:     getenv("JWKS_URL"),
		RedisURL:    getenv("REDIS_URL"),
		NATSURL:     getenv("NATS_URL"),
		SMTPAddr:    getenv("SMTP_ADDR"),
		MailFrom:    getenv("MAIL_FROM"),
		PublicURL:   getenv("PUBLIC_URL"),
		StaffEmail:  getenv("STAFF_EMAIL"),
		PaymentsURL: getenv("PAYMENTS_URL"),
		PaymentsKey: getenv("PAYMENTS_KEY"),
	}
	var errs []error
	if err := c.LogLevel.UnmarshalText([]byte(or(getenv("LOG_LEVEL"), "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	d, err := time.ParseDuration(or(getenv("SHUTDOWN_TIMEOUT"), "10s"))
	if err != nil {
		errs = append(errs, fmt.Errorf("SHUTDOWN_TIMEOUT: %w", err))
	}
	c.ShutdownTimeout = d
	// On a laptop a service stops at once. In a cluster it waits for its callers to move on.
	if c.ShutdownDelay, err = time.ParseDuration(or(getenv("SHUTDOWN_DELAY"), "0s")); err != nil {
		errs = append(errs, fmt.Errorf("SHUTDOWN_DELAY: %w", err))
	}
	c.EntitlementsURL = getenv("ENTITLEMENTS_URL")
	c.MeteringURL = getenv("METERING_URL")
	c.NotifyURL = getenv("NOTIFY_URL")
	c.AuditURL = getenv("AUDIT_URL")
	c.AnalyticsURL = getenv("ANALYTICS_URL")
	c.AuditKey = getenv("AUDIT_SIGNING_KEY")
	c.StaffJWKSURL = getenv("STAFF_JWKS_URL")
	c.StaffKey = getenv("STAFF_SIGNING_KEY")
	c.StaffIssuer = getenv("STAFF_OIDC_ISSUER")
	c.StaffClientID = getenv("STAFF_OIDC_CLIENT_ID")
	c.StaffSecret = getenv("STAFF_OIDC_CLIENT_SECRET")
	c.AdminURL = getenv("ADMIN_URL")
	c.KeysURL = getenv("KEYS_DATABASE_URL")
	c.RootKeys = getenv("ROOT_KEYS")
	c.FilesDir = getenv("FILES_DIR")
	c.LinkKey = getenv("LINK_SIGNING_KEY")
	c.ClickHouseURL = getenv("CLICKHOUSE_URL")
	c.ClickHouseOwner = getenv("CLICKHOUSE_OWNER_URL")
	c.TemporalAddr = getenv("TEMPORAL_ADDR")
	c.WebhookSecret = getenv("PAYMENTS_WEBHOOK_SECRET")
	// Telemetry goes to one collector, and nowhere without one. On a laptop we
	// keep every trace; in prod one in ten, unless somebody says otherwise.
	c.TelemetryURL = getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	ratio := "1"
	if c.Env == "prod" {
		ratio = "0.1"
	}
	ratio = or(getenv("OTEL_TRACES_SAMPLER_ARG"), ratio)
	if c.TraceRatio, err = strconv.ParseFloat(ratio, 64); err != nil || c.TraceRatio < 0 || c.TraceRatio > 1 {
		errs = append(errs, fmt.Errorf("OTEL_TRACES_SAMPLER_ARG: %q is not a share from 0 to 1", ratio))
	}
	// In a cluster, every copy says which one it is. On a laptop there's one.
	c.Instance = getenv("POD_NAME")
	// Profiles are off unless a private address is given for them.
	c.DebugAddr = getenv("DEBUG_ADDR")
	// Without a limit, a service takes every request it's sent, however late they'll be.
	limit := or(getenv("MAX_IN_FLIGHT"), "0")
	if c.MaxInFlight, err = strconv.Atoi(limit); err != nil || c.MaxInFlight < 0 {
		errs = append(errs, fmt.Errorf("MAX_IN_FLIGHT: %q is not a number of requests", limit))
	}
	// A request that takes longer than this has lost its customer already.
	if c.RequestTimeout, err = time.ParseDuration(or(getenv("REQUEST_TIMEOUT"), "2s")); err != nil {
		errs = append(errs, fmt.Errorf("REQUEST_TIMEOUT: %w", err))
	}
	// Two weeks, unless a demo needs a trial it can watch end.
	if c.TrialLength, err = time.ParseDuration(or(getenv("TRIAL_LENGTH"), "336h")); err != nil {
		errs = append(errs, fmt.Errorf("TRIAL_LENGTH: %w", err))
	}
	// A period lasts its price's interval: a month, or a year. Only a demo sets this.
	if c.PeriodLength, err = time.ParseDuration(or(getenv("PERIOD_LENGTH"), "0s")); err != nil {
		errs = append(errs, fmt.Errorf("PERIOD_LENGTH: %w", err))
	}
	// Counters are checked every minute, and a period is billed an hour after it ends.
	if c.QuotaEvery, err = time.ParseDuration(or(getenv("QUOTA_EVERY"), "1m")); err != nil {
		errs = append(errs, fmt.Errorf("QUOTA_EVERY: %w", err))
	}
	if c.QuotaCloseAfter, err = time.ParseDuration(or(getenv("QUOTA_CLOSE_AFTER"), "1h")); err != nil {
		errs = append(errs, fmt.Errorf("QUOTA_CLOSE_AFTER: %w", err))
	}
	// Try again after three days, four more and a week more. Suspend after three
	// weeks, and give up a month after that.
	for wait := range strings.SplitSeq(or(getenv("DUNNING_RETRIES"), "72h,96h,168h"), ",") {
		retry, err := time.ParseDuration(wait)
		if err != nil {
			errs = append(errs, fmt.Errorf("DUNNING_RETRIES: %w", err))
		}
		c.Retries = append(c.Retries, retry)
	}
	if c.Grace, err = time.ParseDuration(or(getenv("DUNNING_GRACE"), "504h")); err != nil {
		errs = append(errs, fmt.Errorf("DUNNING_GRACE: %w", err))
	}
	if c.GiveUp, err = time.ParseDuration(or(getenv("DUNNING_GIVE_UP"), "720h")); err != nil {
		errs = append(errs, fmt.Errorf("DUNNING_GIVE_UP: %w", err))
	}
	// Seven more tries over about a day, and an endpoint that has failed for five
	// days is turned off. A rotated secret signs for a day after its successor.
	for wait := range strings.SplitSeq(or(getenv("WEBHOOK_RETRIES"), "5s,5m,30m,2h,5h,10h,10h"), ",") {
		retry, err := time.ParseDuration(wait)
		if err != nil {
			errs = append(errs, fmt.Errorf("WEBHOOK_RETRIES: %w", err))
		}
		c.WebhookRetries = append(c.WebhookRetries, retry)
	}
	if c.WebhookDisable, err = time.ParseDuration(or(getenv("WEBHOOK_DISABLE_AFTER"), "120h")); err != nil {
		errs = append(errs, fmt.Errorf("WEBHOOK_DISABLE_AFTER: %w", err))
	}
	if c.WebhookOverlap, err = time.ParseDuration(or(getenv("WEBHOOK_OVERLAP"), "24h")); err != nil {
		errs = append(errs, fmt.Errorf("WEBHOOK_OVERLAP: %w", err))
	}
	for addr := range strings.SplitSeq(getenv("EGRESS_ALLOW"), ",") {
		if addr == "" {
			continue
		}
		allowed, err := netip.ParseAddrPort(addr)
		if err != nil {
			errs = append(errs, fmt.Errorf("EGRESS_ALLOW: %w", err))
			continue
		}
		c.EgressAllow = append(c.EgressAllow, allowed)
	}
	// The load balancers in front of the gateway, as addresses or ranges. None
	// means the connection's own address is the client's.
	for proxy := range strings.SplitSeq(getenv("TRUSTED_PROXIES"), ",") {
		if proxy == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(proxy)
		if addr, aerr := netip.ParseAddr(proxy); err != nil && aerr == nil {
			prefix, err = addr.Prefix(addr.BitLen())
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("TRUSTED_PROXIES: %w", err))
			continue
		}
		c.TrustedProxies = append(c.TrustedProxies, prefix)
	}
	// A step of a setup that hasn't worked in an hour won't. A closed
	// organization is kept for thirty days.
	if c.SetupDeadline, err = time.ParseDuration(or(getenv("SETUP_DEADLINE"), "1h")); err != nil {
		errs = append(errs, fmt.Errorf("SETUP_DEADLINE: %w", err))
	}
	if c.GracePeriod, err = time.ParseDuration(or(getenv("GRACE_PERIOD"), "720h")); err != nil {
		errs = append(errs, fmt.Errorf("GRACE_PERIOD: %w", err))
	}
	// Every trail is walked once an hour, and its newest entry signed once an hour.
	if c.VerifyEvery, err = time.ParseDuration(or(getenv("AUDIT_VERIFY_EVERY"), "1h")); err != nil {
		errs = append(errs, fmt.Errorf("AUDIT_VERIFY_EVERY: %w", err))
	}
	if c.SignEvery, err = time.ParseDuration(or(getenv("AUDIT_SIGN_EVERY"), "1h")); err != nil {
		errs = append(errs, fmt.Errorf("AUDIT_SIGN_EVERY: %w", err))
	}
	// A copy's link works for a week. Every service prunes once an hour.
	if c.ExportLife, err = time.ParseDuration(or(getenv("EXPORT_LIFE"), "168h")); err != nil {
		errs = append(errs, fmt.Errorf("EXPORT_LIFE: %w", err))
	}
	if c.RetentionEvery, err = time.ParseDuration(or(getenv("RETENTION_EVERY"), "1h")); err != nil {
		errs = append(errs, fmt.Errorf("RETENTION_EVERY: %w", err))
	}
	c.ServiceKey = getenv("SERVICE_KEY")
	c.services = map[string]string{}
	for name, port := range ports {
		c.services[name] = getenv(strings.ToUpper(name) + "_URL")
		if c.Env == "dev" {
			c.services[name] = or(c.services[name], "http://localhost:"+port)
		}
	}
	switch c.Env {
	case "dev":
		c.DatabaseURL = or(c.DatabaseURL, devURL(service, "app"))
		c.MigrateURL = or(c.MigrateURL, devURL(service, "owner"))
		c.IdentityURL = or(c.IdentityURL, "http://localhost:8081")
		c.MonitorURL = or(c.MonitorURL, "http://localhost:8082")
		c.BillingURL = or(c.BillingURL, "http://localhost:8083")
		c.EntitlementsURL = or(c.EntitlementsURL, "http://localhost:8084")
		c.MeteringURL = or(c.MeteringURL, "http://localhost:8085")
		c.NotifyURL = or(c.NotifyURL, "http://localhost:8086")
		c.AuditURL = or(c.AuditURL, "http://localhost:8087")
		c.AnalyticsURL = or(c.AnalyticsURL, "http://localhost:8088")
		c.KeysURL = or(c.KeysURL, devURL(service+"_keys", "app"))
		// A root key for laptops only. It's in the source code, so it protects nothing.
		c.RootKeys = or(c.RootKeys, "r1:YSByb290IGtleSBmb3IgbGFwdG9wcywgbm90IHByb2Q=")
		// Files go in the project's tmp folder, and links are signed with a key
		// that's in the source code: like the root key, it protects nothing.
		c.FilesDir = or(c.FilesDir, "tmp/files")
		c.LinkKey = or(c.LinkKey, "YSBsaW5rIGtleSBmb3IgbGFwdG9wcywgbm90IHByb2Q=")
		// The service logs in as its own user, and migrations as pulse, which
		// owns the tables. Each service has a database of its own, named after
		// it, except metering, which came first and has pulse.
		store := service
		if service == "metering" {
			store = "pulse"
		}
		c.ClickHouseURL = or(c.ClickHouseURL, "clickhouse://"+service+":"+service+"@localhost:9000/"+store)
		c.ClickHouseOwner = or(c.ClickHouseOwner, "clickhouse://pulse:pulse@localhost:9000/"+store)
		c.JWKSURL = or(c.JWKSURL, "http://localhost:8080/.well-known/jwks.json")
		c.StaffJWKSURL = or(c.StaffJWKSURL, "http://localhost:8089/.well-known/jwks.json")
		// Dex stands in for the company's identity provider, with a client of its own.
		c.StaffIssuer = or(c.StaffIssuer, "http://localhost:5556/dex")
		c.StaffClientID = or(c.StaffClientID, "pulse-admin")
		c.StaffSecret = or(c.StaffSecret, "pulse-admin-dev-secret")
		c.AdminURL = or(c.AdminURL, "http://localhost:8089")
		c.RedisURL = or(c.RedisURL, "redis://localhost:6379")
		c.NATSURL = or(c.NATSURL, "nats://"+service+":"+service+"@localhost:4222")
		c.TemporalAddr = or(c.TemporalAddr, "localhost:7233")
		c.SMTPAddr = or(c.SMTPAddr, "localhost:1025")
		c.MailFrom = or(c.MailFrom, "hello@pulse.test")
		c.PublicURL = or(c.PublicURL, "http://localhost:8080")
		c.StaffEmail = or(c.StaffEmail, "founders@pulse.test")
		// payfake, and the throwaway key and secret it starts with.
		c.PaymentsURL = or(c.PaymentsURL, "http://localhost:8090")
		c.PaymentsKey = or(c.PaymentsKey, "sk_test_payfake")
		c.WebhookSecret = or(c.WebhookSecret, "whsec_payfake_dev")
	case "prod":
		if c.DatabaseURL == "" && slices.Contains(needs, Database) {
			errs = append(errs, errors.New("DATABASE_URL is required in prod"))
		}
		if c.MigrateURL == "" && slices.Contains(needs, Migrate) {
			errs = append(errs, errors.New("MIGRATE_URL is required in prod"))
		}
		if c.IdentityURL == "" && slices.Contains(needs, Identity) {
			errs = append(errs, errors.New("IDENTITY_URL is required in prod"))
		}
		if c.MonitorURL == "" && slices.Contains(needs, Monitor) {
			errs = append(errs, errors.New("MONITOR_URL is required in prod"))
		}
		if c.BillingURL == "" && slices.Contains(needs, Billing) {
			errs = append(errs, errors.New("BILLING_URL is required in prod"))
		}
		if c.EntitlementsURL == "" && slices.Contains(needs, Entitlements) {
			errs = append(errs, errors.New("ENTITLEMENTS_URL is required in prod"))
		}
		if c.MeteringURL == "" && slices.Contains(needs, Metering) {
			errs = append(errs, errors.New("METERING_URL is required in prod"))
		}
		if c.NotifyURL == "" && slices.Contains(needs, Notify) {
			errs = append(errs, errors.New("NOTIFY_URL is required in prod"))
		}
		if c.AuditURL == "" && slices.Contains(needs, Audit) {
			errs = append(errs, errors.New("AUDIT_URL is required in prod"))
		}
		if c.AnalyticsURL == "" && slices.Contains(needs, Analytics) {
			errs = append(errs, errors.New("ANALYTICS_URL is required in prod"))
		}
		if c.AuditKey == "" && slices.Contains(needs, AuditSigning) {
			errs = append(errs, errors.New("AUDIT_SIGNING_KEY is required in prod"))
		}
		if c.ClickHouseURL == "" && slices.Contains(needs, ClickHouse) {
			errs = append(errs, errors.New("CLICKHOUSE_URL is required in prod"))
		}
		if slices.Contains(needs, Keys) && (c.KeysURL == "" || c.RootKeys == "") {
			errs = append(errs, errors.New("KEYS_DATABASE_URL and ROOT_KEYS are required in prod"))
		}
		if c.FilesDir == "" && slices.Contains(needs, Files) {
			errs = append(errs, errors.New("FILES_DIR is required in prod"))
		}
		if c.LinkKey == "" && slices.Contains(needs, Links) {
			errs = append(errs, errors.New("LINK_SIGNING_KEY is required in prod"))
		}
		if c.SigningKey == "" && slices.Contains(needs, Signing) {
			errs = append(errs, errors.New("TOKEN_SIGNING_KEY is required in prod"))
		}
		if slices.Contains(needs, JWKS) && (c.JWKSURL == "" || c.StaffJWKSURL == "") {
			errs = append(errs, errors.New("JWKS_URL and STAFF_JWKS_URL are required in prod"))
		}
		if c.StaffKey == "" && slices.Contains(needs, StaffSigning) {
			errs = append(errs, errors.New("STAFF_SIGNING_KEY is required in prod"))
		}
		if slices.Contains(needs, StaffSSO) &&
			(c.StaffIssuer == "" || c.StaffClientID == "" || c.StaffSecret == "" || c.AdminURL == "") {
			errs = append(errs, errors.New("STAFF_OIDC_ISSUER, STAFF_OIDC_CLIENT_ID, "+
				"STAFF_OIDC_CLIENT_SECRET and ADMIN_URL are required in prod"))
		}
		if c.RedisURL == "" && slices.Contains(needs, Redis) {
			errs = append(errs, errors.New("REDIS_URL is required in prod"))
		}
		if c.NATSURL == "" && slices.Contains(needs, NATS) {
			errs = append(errs, errors.New("NATS_URL is required in prod"))
		}
		if c.TemporalAddr == "" && slices.Contains(needs, Temporal) {
			errs = append(errs, errors.New("TEMPORAL_ADDR is required in prod"))
		}
		if slices.Contains(needs, Payments) && (c.PaymentsKey == "" || c.WebhookSecret == "") {
			errs = append(errs, errors.New("PAYMENTS_KEY and PAYMENTS_WEBHOOK_SECRET are required in prod"))
		}
		if c.ServiceKey == "" && slices.Contains(needs, Self) {
			errs = append(errs, errors.New("SERVICE_KEY is required in prod"))
		}
		if len(c.EgressAllow) > 0 {
			errs = append(errs, errors.New("EGRESS_ALLOW is for development, and never for prod"))
		}
		if slices.Contains(needs, Mail) && (c.SMTPAddr == "" || c.MailFrom == "" || c.PublicURL == "") {
			errs = append(errs, errors.New("SMTP_ADDR, MAIL_FROM and PUBLIC_URL are required in prod"))
		}
	default:
		errs = append(errs, fmt.Errorf("PULSE_ENV: %q is not dev or prod", c.Env))
	}
	return c, errors.Join(errs...)
}

// ports is every service of ours, and the port it answers on, on a laptop.
var ports = map[string]string{
	"gateway": "8080", "identity": "8081", "monitor": "8082", "billing": "8083", "entitlements": "8084",
	"metering": "8085", "notify": "8086", "audit": "8087", "analytics": "8088", "admin": "8089",
	"prober": "8092",
}

// URLOf returns where the service called name answers: its <NAME>_URL, and on
// a laptop, its own port. It's empty for a name that isn't one of ours.
func (c Config) URLOf(name string) string {
	return c.services[name]
}

// devURL is a service's database in the Compose Postgres, as one of its two roles.
// On a laptop, a role's password is its name.
func devURL(service, role string) string {
	name := service + "_" + role
	return "postgres://" + name + ":" + name + "@localhost:5432/" + service
}

// or returns v, or def when v is empty.
func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
