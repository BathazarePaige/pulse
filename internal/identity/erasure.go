package identity

import (
	"context"
	"encoding/json"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/workflow"

	"github.com/dev-marker/pulse/internal/platform/erasure"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Erasure deletes an organization for good, when its grace period is over.
// The order is the lesson. First, every service that seals anything destroys
// the organization's data keys: from then on its secrets are noise, in every
// table, replica and backup. Then every service deletes its own rows, all at
// once. Last, identity keeps a tombstone and the report. The workflow is
// given an ID and nothing else, because its history is kept too.
func Erasure(ctx workflow.Context, org uuid.UUID) error {
	ctx = workflow.WithActivityOptions(ctx, patient)
	var report []tenancy.Removed
	for _, step := range tenancy.KeyHolders {
		var r tenancy.Removed
		if err := do(ctx, step, &r, org); err != nil {
			return err
		}
		report = append(report, r)
	}
	var erasing []workflow.Future
	for _, step := range tenancy.Erasers {
		erasing = append(erasing, start(ctx, step, org))
	}
	for _, f := range erasing {
		var r tenancy.Removed
		if err := f.Get(ctx, &r); err != nil {
			return err
		}
		report = append(report, r)
	}
	return do(ctx, tenancy.Erased, nil, org, report)
}

// DestroyKeys destroys every data key identity holds for an organization.
// Its single sign-on secret is noise from then on, wherever a copy is.
func (s *Steps) DestroyKeys(ctx context.Context, org uuid.UUID) (tenancy.Removed, error) {
	n, err := s.store.keys.Destroy(ctx, org)
	rows := map[string]int64{"data_keys": n}
	return tenancy.Removed{Step: tenancy.DestroyIdentityKeys.Name, Rows: rows, At: time.Now()}, err
}

// erasing is every table where identity keeps an organization's rows,
// children first, and the one it keeps.
var erasing = erasure.Plan{
	Step: tenancy.EraseIdentity,
	Tables: []string{
		"exports", "invitations", "api_key_prefixes", "api_keys", "sso_identities", "sso_connections",
		"holds", "organization_moves", "sessions.organization_id", "workflow_starts.organization_id",
		"members", "memberships", "roles",
	},
	Kept: map[string]string{"erasures": "the report of the erasure itself, beside the tombstone"},
}

// Erase deletes the organization's people who belong nowhere else, every
// copy of it that's still in the file store, then every row identity keeps of it.
func (s *Steps) Erase(ctx context.Context, org uuid.UUID) (tenancy.Removed, error) {
	people, err := s.store.ErasePeople(ctx, org)
	if err != nil {
		return tenancy.Removed{}, err
	}
	dir := "exports/" + org.String() + "/"
	copies, err := s.files.List(ctx, dir)
	if err != nil {
		return tenancy.Removed{}, err
	}
	if err := s.files.Delete(ctx, dir); err != nil {
		return tenancy.Removed{}, err
	}
	r, err := erasure.Delete(ctx, s.store.db, org, erasing)
	r.Rows["users"], r.Rows["export files"] = people, int64(len(copies))
	return r, err
}

// ErasePeople deletes the accounts of an organization's people who are in
// no other organization: their password, their second factor and their
// sessions go with them. Somebody who's in another one, like a consultant,
// keeps their account, and only loses this membership.
func (s *PostgresStore) ErasePeople(ctx context.Context, org uuid.UUID) (int64, error) {
	var n int64
	err := tenant.InTx(tenant.With(ctx, org), s.db, func(tx pgx.Tx) error {
		const people = "SELECT user_id FROM members WHERE tenant_id = $1 AND user_id IS NOT NULL"
		rows, _ := tx.Query(ctx, people, org)
		all, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		var alone []uuid.UUID
		for _, person := range all {
			// A person can read their own memberships, in every organization.
			const as = "SELECT set_config('app.user_id', $1, true)"
			if _, err := tx.Exec(ctx, as, person.String()); err != nil {
				return err
			}
			var elsewhere bool
			const other = "SELECT EXISTS (SELECT 1 FROM memberships WHERE user_id = $1 AND tenant_id <> $2)"
			if err := tx.QueryRow(ctx, other, person, org).Scan(&elsewhere); err != nil {
				return err
			}
			if !elsewhere {
				alone = append(alone, person)
			}
		}
		tag, err := tx.Exec(ctx, "DELETE FROM users WHERE id = ANY($1)", alone)
		n = tag.RowsAffected()
		return err
	})
	return n, err
}

// Erased is the last step: what's left of the organization is a tombstone,
// its ID and dates, and the report of what every service removed.
func (s *Steps) Erased(ctx context.Context, org uuid.UUID, report []tenancy.Removed) error {
	body, err := json.Marshal(report)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) error {
		const tombstone = `UPDATE organizations
			SET state = 'erased', name = '', slug = id::text, kept_until = NULL, state_changed_at = now()
			WHERE id = $1 AND state = 'expired'`
		if _, err := tx.Exec(ctx, tombstone, org); err != nil {
			return err
		}
		const keep = `INSERT INTO erasures (organization_id, report) VALUES ($1, $2)
			ON CONFLICT (organization_id) DO NOTHING`
		_, err := tx.Exec(ctx, keep, org, body)
		return err
	})
}
