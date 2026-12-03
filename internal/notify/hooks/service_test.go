package hooks

import (
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"

	webhooksv1 "github.com/dev-marker/pulse/gen/pulse/webhooks/v1"
	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/rpc/rpctest"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant/tenanttest"
)

// Every call refuses a caller with no token.
func TestEveryCallNeedsAToken(t *testing.T) {
	srv := server.New(discard)
	opts := rpc.HandlerOptions(discard, authn.NewVerifier(authn.Keys{}))
	Mount(srv, NewHandler(nil, nil, false, time.Hour), opts)
	rpctest.RequireToken(t, srv, "pulse.webhooks.v1")
}

// Owners and admins manage webhooks, and members don't.
func TestPermissionMatrix(t *testing.T) {
	signer := authn.NewSigner(authn.NewKey())
	srv := server.New(discard)
	db := pgtest.Open(t, "notify", migrations.FS)
	opts := rpc.HandlerOptions(discard, authn.NewVerifier(signer.Keys()))
	Mount(srv, NewHandler(db, keys(t), false, time.Hour), opts)
	rpctest.Matrix(t, srv, signer, "pulse.webhooks.v1")
}

// An endpoint's URL is https, without a password in it, unless it's a laptop.
func TestEndpointURLs(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	_, ctx := acme(t, db)
	cases := []struct {
		url  string
		http bool
		want connect.Code
	}{
		{"https://hooks.acme.test/pulse", false, 0},
		{"http://hooks.acme.test/pulse", false, connect.CodeInvalidArgument},
		{"http://127.0.0.1:9901/", true, 0},
		{"https://ada:secret@hooks.acme.test/", false, connect.CodeInvalidArgument},
		{"/pulse", false, connect.CodeInvalidArgument},
	}
	for _, c := range cases {
		req := &webhooksv1.CreateEndpointRequest{Url: c.url}
		_, err := NewHandler(db, keys(t), c.http, time.Hour).CreateEndpoint(ctx, req)
		if connect.CodeOf(err) != c.want && !(err == nil && c.want == 0) {
			t.Errorf("%s: got %v", c.url, err)
		}
	}
}

// Every tenant table keeps tenants apart.
func TestTablesDoNotLeak(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	e := `INSERT INTO webhook_endpoints (tenant_id, url, secret_sealed)
		VALUES ($1, 'https://a.test', 's1:1:c2VhbGVk') RETURNING id`
	m := `INSERT INTO webhook_messages (tenant_id, type, body)
		VALUES ($1, 'monitor.down', '{}') RETURNING id`
	d := `INSERT INTO webhook_deliveries (tenant_id, message_id, endpoint_id)
		SELECT $1, m.id, e.id FROM e, m`
	tables := map[string]string{
		"webhook_endpoints":  e,
		"webhook_messages":   m,
		"webhook_deliveries": `WITH e AS (` + e + `), m AS (` + m + `) ` + d + ` RETURNING id`,
		"webhook_attempts": `WITH e AS (` + e + `), m AS (` + m + `), d AS (` + d + ` RETURNING id)
			INSERT INTO webhook_attempts (tenant_id, delivery_id, at, took_ms)
			SELECT $1, id, now(), 12 FROM d RETURNING id`,
	}
	for table, insert := range tables {
		t.Run(table, func(t *testing.T) {
			tenanttest.NoLeak(t, db, table, insert, uuid.NewV7(), uuid.NewV7())
		})
	}
}
