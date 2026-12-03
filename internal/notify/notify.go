package notify

import (
	"context"
	"encoding/json"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Notify records that something happened, as a notification of kind with data
// for its template, and a delivery for every person it's for, on every channel
// they haven't turned off. It runs in the transaction of the event it's about,
// so an event handled twice is still one notification, and every delivery
// exists exactly once. Sending is somebody else's job, from due on.
func Notify(ctx context.Context, tx pgx.Tx, kind Kind, data any, due time.Time) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	org, _ := tenant.From(ctx)
	var id uuid.UUID
	const add = `INSERT INTO notifications (tenant_id, kind, data) VALUES ($1, $2, $3) RETURNING id`
	if err := tx.QueryRow(ctx, add, org, kind.Name, payload).Scan(&id); err != nil {
		return err
	}
	return fanOut(ctx, tx, org, id, kind.Topic, due)
}

// fanOut makes a delivery of a notification for every member its topic is
// for, on every channel they haven't turned off, and puts each in the queue.
// Nobody may turn off a required topic, whatever their preferences say.
func fanOut(ctx context.Context, tx pgx.Tx, org, id uuid.UUID, topic Topic, due time.Time) error {
	const fan = `WITH d AS (
		INSERT INTO deliveries (tenant_id, notification_id, user_id, channel, address)
		SELECT m.tenant_id, $2, m.user_id, c.channel, m.email
		FROM members m
		CROSS JOIN unnest($3::text[]) AS c (channel)
		LEFT JOIN preferences p ON p.tenant_id = m.tenant_id AND p.user_id = m.user_id
			AND p.topic = $6 AND p.channel = c.channel
		WHERE m.tenant_id = $1 AND m.left_at IS NULL
			AND ($4::text[] IS NULL OR m.role = ANY ($4))
			AND ($7 OR coalesce(p.enabled, true))
		RETURNING id, tenant_id
	)
	INSERT INTO sends (delivery_id, tenant_id, due_at) SELECT id, tenant_id, $5 FROM d`
	_, err := tx.Exec(ctx, fan, org, id, Channels, topic.To, due, topic.Name, topic.Required)
	return err
}
