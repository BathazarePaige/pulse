package hooks

import (
	"context"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Steps is the webhooks' part of a tenant's life: their secrets, and the
// data keys that seal them.
type Steps struct {
	db   *pgxpool.Pool
	keys *crypt.Keys
}

// NewSteps returns the webhooks' steps, for notify's worker.
func NewSteps(db *pgxpool.Pool, keys *crypt.Keys) *Steps {
	return &Steps{db: db, keys: keys}
}

// Register puts the steps on notify's worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.SealNotify: s.Seal, tenancy.DestroyNotifyKeys: s.DestroyKeys,
	})
}

// DestroyKeys destroys every data key notify holds for an organization. From
// then on, its webhook secrets are noise, wherever a copy of them is.
func (s *Steps) DestroyKeys(ctx context.Context, org uuid.UUID) (tenancy.Removed, error) {
	n, err := s.keys.Destroy(ctx, org)
	rows := map[string]int64{"data_keys": n}
	return tenancy.Removed{Step: tenancy.DestroyNotifyKeys.Name, Rows: rows, At: time.Now()}, err
}

// sealBatch is how many endpoints one transaction seals.
const sealBatch = 100

// Seal moves an organization's webhook secrets onto its newest data key,
// after a rotation. Each batch is a short transaction of its own, and what's
// left is always in the rows themselves, so a run that's stopped is finished
// by the next one.
func (s *Steps) Seal(ctx context.Context, org uuid.UUID) (int, error) {
	newest, err := s.keys.Newest(ctx, org)
	if err != nil {
		return 0, err
	}
	total := 0
	for {
		n, err := s.seal(tenant.With(ctx, org), org, newest)
		total += n
		if err != nil || n < sealBatch {
			return total, err
		}
	}
}

// stale is an endpoint whose secrets aren't on the newest data key yet.
type stale struct {
	ID     uuid.UUID
	Secret string
	Old    *string
}

func (s *Steps) seal(ctx context.Context, org uuid.UUID, newest int) (int, error) {
	n := 0
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		const find = `SELECT id, secret_sealed, old_secret_sealed FROM webhook_endpoints
			WHERE tenant_id = $1
				AND (NOT starts_with(secret_sealed, $2) OR NOT starts_with(old_secret_sealed, $2))
			ORDER BY id LIMIT $3 FOR UPDATE`
		rows, _ := tx.Query(ctx, find, org, crypt.Prefix(newest), sealBatch)
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stale])
		if err != nil {
			return err
		}
		for _, e := range all {
			sealed, err := s.reseal(ctx, secretOf(org, e.ID), &e.Secret)
			if err != nil {
				return err
			}
			old, err := s.reseal(ctx, oldSecretOf(org, e.ID), e.Old)
			if err != nil {
				return err
			}
			const set = `UPDATE webhook_endpoints SET secret_sealed = $3, old_secret_sealed = $4
				WHERE tenant_id = $1 AND id = $2`
			if _, err := tx.Exec(ctx, set, org, e.ID, sealed, old); err != nil {
				return err
			}
		}
		n = len(all)
		return nil
	})
	return n, err
}

// reseal opens one secret, and seals it with the newest key: nil when there's none.
func (s *Steps) reseal(ctx context.Context, f crypt.Field, sealed *string) (*string, error) {
	if sealed == nil {
		return nil, nil
	}
	secret, err := s.keys.Open(ctx, f, *sealed)
	if err != nil {
		return nil, err
	}
	out, err := s.keys.Seal(ctx, f, secret)
	return &out, err
}
