package crypt

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
)

// Rotate gives a tenant a new data key. New values are sealed with it at
// once, and old ones still open with the version they name.
func (k *Keys) Rotate(ctx context.Context, tenant uuid.UUID) (int, error) {
	newest, err := k.Newest(ctx, tenant)
	if err != nil {
		return 0, err
	}
	version, err := k.add(ctx, tenant, newest+1)
	k.forget(tenant)
	return version, err
}

// Rewrap wraps every data key again with the keeper's current root key, a
// batch at a time. The data keys themselves don't change, so nothing sealed
// with them has to. A key whose root the keeper doesn't have is left as it
// is, and counted in the error.
func (k *Keys) Rewrap(ctx context.Context) (int, error) {
	total, lost := 0, 0
	var after slot
	for {
		n, skipped, last, err := k.rewrap(ctx, after, 100)
		total, lost, after = total+n, lost+skipped, last
		if err != nil {
			return total, err
		}
		if n+skipped == 0 {
			break
		}
	}
	if lost > 0 {
		return total, fmt.Errorf("%w: %d data keys", ErrNoRoot, lost)
	}
	return total, nil
}

// rewrap takes the next batch of keys after one, in order.
func (k *Keys) rewrap(ctx context.Context, after slot, batch int) (n, skipped int, last slot, err error) {
	last = after
	err = pgx.BeginFunc(ctx, k.db, func(tx pgx.Tx) error {
		const old = `SELECT tenant_id, version, root_key, wrapped FROM data_keys
			WHERE root_key <> $1 AND (tenant_id, version) > ($2, $3)
			ORDER BY tenant_id, version LIMIT $4 FOR UPDATE`
		rows, _ := tx.Query(ctx, old, k.keeper.Current(), after.tenant, after.version, batch)
		type row struct {
			Tenant  uuid.UUID
			Version int
			Root    string
			Wrapped []byte
		}
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
		if err != nil {
			return err
		}
		for _, r := range all {
			last = slot{r.Tenant, r.Version}
			owner := k.ownerOf(r.Tenant, r.Version)
			key, err := k.keeper.Unwrap(ctx, owner, Wrapped{Root: r.Root, Key: r.Wrapped})
			if errors.Is(err, ErrNoRoot) {
				skipped++
				continue
			}
			if err != nil {
				return err
			}
			w, err := k.keeper.Wrap(ctx, owner, key)
			if err != nil {
				return err
			}
			const set = `UPDATE data_keys SET root_key = $3, wrapped = $4
				WHERE tenant_id = $1 AND version = $2`
			if _, err := tx.Exec(ctx, set, r.Tenant, r.Version, w.Root, w.Key); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, skipped, last, err
}

// Roots counts the data keys each root key wraps. A root key can be retired
// once it wraps none.
func (k *Keys) Roots(ctx context.Context) (map[string]int, error) {
	rows, _ := k.db.Query(ctx, "SELECT root_key, count(*) FROM data_keys GROUP BY root_key")
	out := map[string]int{}
	var root string
	var n int
	_, err := pgx.ForEachRow(rows, []any{&root, &n}, func() error {
		out[root] = n
		return nil
	})
	return out, err
}

// forget drops a tenant's keys from this copy's memory.
func (k *Keys) forget(tenant uuid.UUID) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for s := range k.cache {
		if s.tenant == tenant {
			delete(k.cache, s)
		}
	}
}
