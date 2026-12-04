package notify

import (
	"slices"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"

	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/rpc/rpctest"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant/tenanttest"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Every call refuses a caller with no token, the stream too.
func TestEveryCallNeedsAToken(t *testing.T) {
	srv := server.New(discard)
	Mount(srv, NewHandler(nil, NewHub()), rpc.HandlerOptions(discard, authn.NewVerifier(authn.Keys{})))
	rpctest.RequireToken(t, srv, "pulse.notify.v1")
}

// Everybody may read their own inbox and choose what they hear, the stream
// too, whatever their role.
func TestPermissionMatrix(t *testing.T) {
	signer := authn.NewSigner(authn.NewKey())
	srv := server.New(discard)
	db := pgtest.Open(t, "notify", migrations.FS)
	Mount(srv, NewHandler(db, NewHub()), rpc.HandlerOptions(discard, authn.NewVerifier(signer.Keys())))
	rpctest.Matrix(t, srv, signer, "pulse.notify.v1")
}

// Grace turns monitor emails off: the next alert reaches her inbox, and only
// Ada's email. Billing can't be turned off, and money still reaches Ada.
func TestPreferences(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	org, ada, grace := acme(t, db)
	h := NewHandler(db, NewHub())
	mute := &notifyv1.SetPreferenceRequest{Topic: "monitors", Channel: "email", Enabled: false}
	if _, err := h.SetPreference(as(t.Context(), org, grace), mute); err != nil {
		t.Fatal(err)
	}
	handle(t, db, "notify-uptime", Uptime, down(t, org, "shop", time.Now().UTC()))
	want := []string{"ada email", "ada inbox", "grace inbox"}
	if got := deliveries(t, db, org, MonitorDown); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	money := &notifyv1.SetPreferenceRequest{Topic: "billing", Channel: "email", Enabled: false}
	_, err := h.SetPreference(as(t.Context(), org, ada), money)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("got %v, want billing to stay on", err)
	}
	handle(t, db, "notify-accounts", Money, news(t, org, events.AccountSuspended, time.Now().UTC(),
		&billingv1.SubscriptionChanged{}))
	got := deliveries(t, db, org, AccountSuspended)
	if !slices.Equal(got, []string{"ada email", "ada inbox"}) {
		t.Fatalf("got %v, want Ada's, the owner's, and not Grace's", got)
	}
	prefs, err := h.GetPreferences(as(t.Context(), org, grace), &notifyv1.GetPreferencesRequest{})
	off := slices.IndexFunc(prefs.GetPreferences(), func(p *notifyv1.Preference) bool {
		return p.GetTopic() == "monitors" && p.GetChannel() == "email" && !p.GetEnabled()
	})
	if err != nil || off < 0 {
		t.Fatalf("got %v, %v, want monitor emails off for Grace", prefs, err)
	}
}

// Every tenant table keeps tenants apart.
func TestTablesDoNotLeak(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	n := `INSERT INTO notifications (tenant_id, kind, data) VALUES ($1, 'welcome', '{}') RETURNING id`
	tables := map[string]string{
		"organizations": `INSERT INTO organizations (tenant_id, name) VALUES ($1, 'Acme Inc') RETURNING id`,
		"members": `INSERT INTO members (tenant_id, user_id, email, role, changed_at)
			VALUES ($1, uuidv7(), 'ada@acme.test', 'owner', now()) RETURNING id`,
		"notifications": n,
		"deliveries": `WITH n AS (` + n + `)
			INSERT INTO deliveries (tenant_id, notification_id, user_id, channel, address)
			SELECT $1, id, uuidv7(), 'email', 'ada@acme.test' FROM n RETURNING id`,
		"preferences": `INSERT INTO preferences (tenant_id, user_id, topic, channel, enabled)
			VALUES ($1, uuidv7(), 'monitors', 'email', false) RETURNING id`,
		"inbox": `WITH n AS (` + n + `) INSERT INTO inbox (tenant_id, user_id, notification_id, title, body)
			SELECT $1, uuidv7(), id, 'shop is down', '' FROM n RETURNING id`,
	}
	for table, insert := range tables {
		t.Run(table, func(t *testing.T) {
			tenanttest.NoLeak(t, db, table, insert, uuid.NewV7(), uuid.NewV7())
		})
	}
}

// Only identity may send an account's email: every other service is refused,
// and so is a stranger who signs as identity with a key of its own.
func TestWhoMayCall(t *testing.T) {
	services := rpctest.Services()
	srv := server.New(discard)
	db := pgtest.Open(t, "notify", migrations.FS)
	tokens := authn.NewVerifier(authn.Keys{}).WithCallers(rpctest.Trusting(services))
	opts := rpc.HandlerOptions(discard, tokens)
	Mount(srv, NewHandler(db, NewHub()), opts)
	rpctest.Callers(t, srv, services, "pulse.notify.v1")
}
