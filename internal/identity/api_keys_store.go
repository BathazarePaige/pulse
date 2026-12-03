package identity

import (
	"context"
	"crypto/subtle"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A Key is an API key, without its secret.
type Key struct {
	ID         uuid.UUID
	Tenant     uuid.UUID
	Name       string
	Prefix     string
	Scopes     []string
	CreatedBy  uuid.UUID
	CreatedAt  time.Time
	LastUsedAt *time.Time
	ExpiresAt  *time.Time
	RevokedAt  *time.Time
	OldUntil   *time.Time // when the secret before the latest rotation stops working
	Suspended  bool       // billing has suspended its organization
}

func keyOf(row db.ApiKey) Key {
	return Key{
		ID: row.ID, Tenant: row.TenantID, Name: row.Name, Prefix: row.Prefix, Scopes: row.Scopes,
		CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt,
		ExpiresAt: row.ExpiresAt, RevokedAt: row.RevokedAt, OldUntil: row.OldUntil,
	}
}

// CreateAPIKey stores a new key for the tenant in ctx, and its prefix, in one
// transaction.
func (s *PostgresStore) CreateAPIKey(ctx context.Context, k Key, hash []byte) (Key, error) {
	var row db.ApiKey
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) (err error) {
		row, err = q.CreateAPIKey(ctx, db.CreateAPIKeyParams{
			TenantID: org, Name: k.Name, Prefix: k.Prefix, SecretHash: hash, Scopes: k.Scopes,
			CreatedBy: k.CreatedBy, ExpiresAt: k.ExpiresAt,
		})
		if err != nil {
			return err
		}
		return q.AddAPIKeyPrefix(ctx, db.AddAPIKeyPrefixParams{Prefix: k.Prefix, TenantID: org})
	})
	return keyOf(row), err
}

// ListAPIKeys returns the keys of the tenant in ctx, newest first.
func (s *PostgresStore) ListAPIKeys(ctx context.Context) ([]Key, error) {
	var keys []Key
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) error {
		rows, err := q.ListAPIKeys(ctx, org)
		for _, row := range rows {
			keys = append(keys, keyOf(row))
		}
		return err
	})
	return keys, err
}

// RotateAPIKey gives a key a new secret hash, and keeps the old one for the
// overlap. A revoked key, or one that isn't there, is ErrNotFound.
func (s *PostgresStore) RotateAPIKey(
	ctx context.Context, id uuid.UUID, hash []byte, overlap time.Duration,
) (Key, error) {
	var row db.ApiKey
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) (err error) {
		row, err = q.RotateAPIKey(ctx, db.RotateAPIKeyParams{
			TenantID: org, ID: id, SecretHash: hash, Overlap: int32(overlap / time.Second),
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	return keyOf(row), err
}

// RevokeAPIKey stops a key, or returns ErrNotFound.
func (s *PostgresStore) RevokeAPIKey(ctx context.Context, id uuid.UUID) (Key, error) {
	var row db.ApiKey
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) (err error) {
		row, err = q.RevokeAPIKey(ctx, db.RevokeAPIKeyParams{TenantID: org, ID: id})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	return keyOf(row), err
}

// APIKey returns the key with this prefix when hash is its secret's, or the
// old secret's during an overlap, and the key is neither revoked nor expired.
// Anything else is ErrNoKey.
func (s *PostgresStore) APIKey(ctx context.Context, prefix string, hash []byte, now time.Time) (Key, error) {
	org, err := s.q.APIKeyTenant(ctx, prefix)
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, ErrNoKey
	}
	if err != nil {
		return Key{}, err
	}
	var key Key
	// The fifth place we pick the tenant ourselves. The prefix's row names it.
	err = s.inTenant(tenant.With(ctx, org), func(q *db.Queries, org uuid.UUID) error {
		row, err := q.GetAPIKey(ctx, db.GetAPIKeyParams{TenantID: org, Prefix: prefix})
		if err != nil {
			return err
		}
		// Both comparisons, every time, and each in constant time.
		current := subtle.ConstantTimeCompare(row.SecretHash, hash) == 1
		old := subtle.ConstantTimeCompare(row.OldHash, hash) == 1 && row.OldUntil != nil &&
			now.Before(*row.OldUntil)
		expired := row.ExpiresAt != nil && !now.Before(*row.ExpiresAt)
		if !current && !old || row.RevokedAt != nil || expired {
			return ErrNoKey
		}
		key = keyOf(db.ApiKey{
			ID: row.ID, TenantID: row.TenantID, Prefix: row.Prefix, Scopes: row.Scopes,
		})
		key.Suspended = row.Suspended
		// When it was last used, to the minute: a busy key isn't a write per request.
		if row.LastUsedAt == nil || now.Sub(*row.LastUsedAt) >= time.Minute {
			return q.TouchAPIKey(ctx, db.TouchAPIKeyParams{TenantID: org, ID: row.ID})
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, ErrNoKey
	}
	return key, err
}
