// Package tenant carries the tenant a request works for, in the context,
// and all the way into the database transaction.
package tenant

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNoTenant means somebody asked for tenant data without saying whose.
var ErrNoTenant = errors.New("tenant: no tenant in the context")

type (
	key         struct{}
	platformKey struct{}
)

// Platform returns a context that works for Pulse itself: the nil tenant,
// whose rows are Pulse's own and no customer's, like the trail of changes
// that belong to nobody. From still says there's no tenant in it.
func Platform(ctx context.Context) context.Context {
	return context.WithValue(With(ctx, uuid.Nil()), platformKey{}, true)
}

// With returns a context that works for the tenant with this ID.
func With(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, key{}, id)
}

// From returns the tenant that ctx works for, and false when it has none.
func From(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(key{}).(uuid.UUID)
	return id, ok && id != uuid.Nil()
}

// InTx runs fn in a transaction that only sees the rows of the tenant in ctx.
// Without a tenant it returns ErrNoTenant, and never touches the database.
func InTx(ctx context.Context, db *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	id, ok := From(ctx)
	if platform, _ := ctx.Value(platformKey{}).(bool); !ok && !platform {
		return ErrNoTenant
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// true means local: the setting is gone when this transaction ends.
		const set = "SELECT set_config('app.tenant_id', $1, true)"
		if _, err := tx.Exec(ctx, set, id.String()); err != nil {
			return fmt.Errorf("tenant: %w", err)
		}
		return fn(tx)
	})
}
