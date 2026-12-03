package notify

import (
	"testing"
	"uuid"

	"github.com/dev-marker/pulse/internal/notify/migrations"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
)

// What an organization leaves in notify: who's who, a notification with an
// email and an inbox item, a preference, a webhook endpoint with a message,
// a delivery, an attempt and its place in the queue, and an event.
var seed = []string{
	`INSERT INTO organizations (tenant_id, name) VALUES ($1, 'Acme Inc')`,
	`INSERT INTO members (tenant_id, user_id, email, role, changed_at)
		VALUES ($1, uuidv7(), 'ada@acme.test', 'owner', now())`,
	`INSERT INTO notifications (id, tenant_id, kind, data) VALUES (uuidv7(), $1, 'monitor_down', '{}')`,
	`INSERT INTO deliveries (id, tenant_id, notification_id, user_id, channel, address)
		SELECT uuidv7(), $1, n.id, m.user_id, 'email', m.email
		FROM notifications n, members m WHERE n.tenant_id = $1 AND m.tenant_id = $1`,
	`INSERT INTO sends (delivery_id, tenant_id, due_at)
		SELECT id, $1, now() + interval '1 day' FROM deliveries WHERE tenant_id = $1`,
	`INSERT INTO inbox (tenant_id, user_id, notification_id, title, body)
		SELECT $1, m.user_id, n.id, 'Checkout is down', 'since 23:41'
		FROM notifications n, members m WHERE n.tenant_id = $1 AND m.tenant_id = $1`,
	`INSERT INTO preferences (tenant_id, user_id, topic, channel, enabled)
		SELECT $1, user_id, 'monitors', 'email', false FROM members WHERE tenant_id = $1`,
	`INSERT INTO webhook_endpoints (id, tenant_id, url, secret_sealed)
		VALUES (uuidv7(), $1, 'https://hooks.acme.test/pulse', 's1:1:c2VhbGVk')`,
	`INSERT INTO webhook_messages (id, tenant_id, type, body)
		VALUES (uuidv7(), $1, 'monitor.down', '\x7b7d')`,
	`INSERT INTO webhook_deliveries (id, tenant_id, message_id, endpoint_id)
		SELECT uuidv7(), $1, m.id, e.id FROM webhook_messages m, webhook_endpoints e
		WHERE m.tenant_id = $1 AND e.tenant_id = $1`,
	`INSERT INTO webhook_attempts (tenant_id, delivery_id, at, took_ms)
		SELECT $1, id, now(), 12 FROM webhook_deliveries WHERE tenant_id = $1`,
	`INSERT INTO webhook_queue (delivery_id, tenant_id, endpoint_id, due_at)
		SELECT id, $1, endpoint_id, now() + interval '1 day'
		FROM webhook_deliveries WHERE tenant_id = $1`,
	`INSERT INTO outbox (tenant_id, type, payload, published_at) VALUES ($1, 'test', '\x00', now())`,
}

func TestEveryTenantTableIsErased(t *testing.T) {
	db := pgtest.Open(t, "notify", migrations.FS)
	erasuretest.Covers(t, db, erasing)
	acme, globex := uuid.NewV7(), uuid.NewV7()
	erasuretest.Seed(t, db, acme, seed...)
	erasuretest.Seed(t, db, globex, seed...)
	before := erasuretest.Count(t, db, globex)
	steps := NewSteps(db, nil)
	for range 2 {
		if _, err := steps.Erase(t.Context(), acme); err != nil {
			t.Fatal(err)
		}
	}
	erasuretest.Erased(t, db, erasing, acme, globex, before)
}
