package notify

import (
	"context"
	"encoding/json"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// How long alerts wait for each other. An alert waits quiet for another one
// to join it, and every one that joins waits quiet again, up to most after
// the first. So one monitor down is one message, quiet after we hear of it,
// and fifty that fall over together are one message too.
const (
	quiet = 20 * time.Second
	most  = 2 * time.Minute
)

// Uptime is the handler for monitor's down and up events.
func Uptime(ctx context.Context, tx pgx.Tx, e events.Event) error {
	org, err := orgName(ctx, tx)
	if err != nil {
		return err
	}
	switch e.Type {
	case events.MonitorDown:
		var down monitorv1.MonitorDown
		if err := e.Decode(&down); err != nil {
			return err
		}
		a := Alert{Name: down.GetName(), Error: down.GetError(), Since: down.GetSince().AsTime()}
		return group(ctx, tx, MonitorDown, org, a, e.Time)
	case events.MonitorUp:
		var up monitorv1.MonitorUp
		if err := e.Decode(&up); err != nil {
			return err
		}
		took := up.GetCheckedAt().AsTime().Sub(up.GetDownSince().AsTime())
		a := Alert{Name: up.GetName(), DownFor: took}
		return group(ctx, tx, MonitorUp, org, a, e.Time)
	}
	return nil
}

// group adds an alert to the notification of its kind that's still open, or
// opens one. Its deliveries are due when it closes, and every alert that
// joins moves that on, by quiet, and never past most after it opened.
func group(ctx context.Context, tx pgx.Tx, kind Kind, org string, a Alert, at time.Time) error {
	tid, _ := tenant.From(ctx)
	item, err := json.Marshal([]Alert{a})
	if err != nil {
		return err
	}
	var id uuid.UUID
	var closes time.Time
	const join = `UPDATE notifications
		SET data = jsonb_set(data, '{Monitors}', data->'Monitors' || $3::jsonb),
			open_until = least($4::timestamptz + $5 * interval '1 second',
				created_at + $6 * interval '1 second')
		WHERE id = (
			SELECT id FROM notifications WHERE tenant_id = $1 AND kind = $2 AND open_until > $4
			ORDER BY id DESC LIMIT 1 FOR UPDATE
		)
		RETURNING id, open_until`
	row := tx.QueryRow(ctx, join, tid, kind.Name, item, at, quiet.Seconds(), most.Seconds())
	err = row.Scan(&id, &closes)
	switch {
	case err == nil:
		const later = `UPDATE sends SET due_at = $2
			WHERE delivery_id IN (SELECT id FROM deliveries WHERE notification_id = $1)`
		_, err = tx.Exec(ctx, later, id, closes)
		return err
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	data, err := json.Marshal(Alerts{Org: org, Monitors: []Alert{a}})
	if err != nil {
		return err
	}
	closes = at.Add(quiet)
	const open = `INSERT INTO notifications (tenant_id, kind, data, open_until, created_at)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`
	if err := tx.QueryRow(ctx, open, tid, kind.Name, data, closes, at).Scan(&id); err != nil {
		return err
	}
	return fanOut(ctx, tx, tid, id, kind.Topic, closes)
}
