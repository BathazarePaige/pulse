package notify

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Organization is the handler for pulse.identity.organization.created. We
// keep its name and its owner, and we welcome them, in one transaction.
func Organization(ctx context.Context, tx pgx.Tx, e events.Event) error {
	var created identityv1.OrganizationCreated
	if err := e.Decode(&created); err != nil {
		return err
	}
	const save = `INSERT INTO organizations (tenant_id, name) VALUES ($1, $2)
		ON CONFLICT (tenant_id) DO UPDATE SET name = $2, updated_at = now()`
	if _, err := tx.Exec(ctx, save, e.Tenant, created.GetName()); err != nil {
		return err
	}
	owner, err := uuid.Parse(created.GetOwnerUserId())
	if err != nil {
		return err
	}
	err = saveMember(ctx, tx, owner, created.GetOwnerEmail(), authz.Owner, nil, e.Time)
	if err != nil {
		return err
	}
	return Notify(ctx, tx, Welcome, Org{Org: created.GetName()}, e.Time)
}

// Member is the handler for identity's membership events: who's in each
// organization, at which address, and in which role. The newest word wins, so
// an event twice, or two out of order, leave our copy as identity has it.
func Member(ctx context.Context, tx pgx.Tx, e events.Event) error {
	var m identityv1.Membership
	if err := e.Decode(&m); err != nil {
		return err
	}
	user, err := uuid.Parse(m.GetUserId())
	if err != nil {
		return err
	}
	var left *time.Time
	if e.Type == events.MemberLeft {
		left = &e.Time
	}
	return saveMember(ctx, tx, user, m.GetEmail(), m.GetRole(), left, e.Time)
}

// saveMember writes what we heard about one member at a moment, unless we've
// heard something newer.
func saveMember(
	ctx context.Context, tx pgx.Tx, user uuid.UUID, email, role string, left *time.Time, at time.Time,
) error {
	org, _ := tenant.From(ctx)
	const save = `INSERT INTO members (tenant_id, user_id, email, role, left_at, changed_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, user_id) DO UPDATE
		SET email = $3, role = $4, left_at = $5, changed_at = $6
		WHERE members.changed_at < $6`
	_, err := tx.Exec(ctx, save, org, user, email, role, left, at)
	return err
}

// orgName is the organization's name, as we heard it when it was created.
func orgName(ctx context.Context, tx pgx.Tx) (string, error) {
	org, _ := tenant.From(ctx)
	var name string
	const get = "SELECT name FROM organizations WHERE tenant_id = $1"
	err := tx.QueryRow(ctx, get, org).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "Your organization", nil // we haven't heard of it yet: no reason to stay quiet
	}
	return name, err
}
