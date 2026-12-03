// Package hooks sends webhooks: what happens in an organization, told to the
// systems it chose.
package hooks

import (
	"context"
	"encoding/json"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Handle is the handler for the events customers can hear about. It writes
// one message, and a delivery of it for every endpoint that wants its type,
// in the event's transaction. An event handled twice makes nothing twice,
// and nothing is sent here: the sender does that.
func Handle(ctx context.Context, tx pgx.Tx, e events.Event) error {
	typ, data, err := public(e)
	if err != nil || typ == "" {
		return err
	}
	body, err := json.Marshal(Payload{Type: typ, Timestamp: e.Time, Data: data})
	if err != nil {
		return err
	}
	_, err = add(ctx, tx, typ, body, nil)
	return err
}

// add writes a message, and a delivery of it to every endpoint that wants
// its type, or to the one endpoint only. A delivery to an endpoint that's on
// is queued. One that's off has failed already, so it can be recovered later.
func add(ctx context.Context, tx pgx.Tx, typ string, body []byte, only *uuid.UUID) (uuid.UUID, error) {
	org, _ := tenant.From(ctx)
	var id uuid.UUID
	const message = `INSERT INTO webhook_messages (tenant_id, type, body) VALUES ($1, $2, $3) RETURNING id`
	if err := tx.QueryRow(ctx, message, org, typ, body).Scan(&id); err != nil {
		return id, err
	}
	const fan = `WITH d AS (
		INSERT INTO webhook_deliveries (tenant_id, message_id, endpoint_id, status)
		SELECT tenant_id, $2, id, CASE WHEN disabled_at IS NULL THEN 'pending' ELSE 'failed' END
		FROM webhook_endpoints
		WHERE tenant_id = $1 AND (id = $3 OR $3 IS NULL AND (types = '{}' OR $4 = ANY (types)))
		RETURNING id, tenant_id, endpoint_id, status
	)
	INSERT INTO webhook_queue (delivery_id, tenant_id, endpoint_id, due_at)
	SELECT id, tenant_id, endpoint_id, now() FROM d WHERE status = 'pending'`
	_, err := tx.Exec(ctx, fan, org, id, only, typ)
	return id, err
}
