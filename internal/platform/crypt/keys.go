package crypt

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNoKey is a data key that isn't there: destroyed, or never made.
var ErrNoKey = errors.New("crypt: no such data key")

// keep is how long an unwrapped data key stays in memory. A destroyed key
// can open a value on a copy that has it for this long, and no longer.
const keep = time.Minute

// Keys are one service's data keys, kept wrapped in its own keys database,
// and unwrapped by the keeper when they're needed.
type Keys struct {
	db     *pgxpool.Pool
	keeper Keeper
	owner  string // the service, in what every data key is wrapped with

	mu    sync.Mutex
	cache map[slot]cached
}

// slot is one data key of one tenant. Version 0 is its newest.
type slot struct {
	tenant  uuid.UUID
	version int
}

type cached struct {
	version int
	key     []byte
	until   time.Time
}

// NewKeys returns the data keys in db, for the service owner.
func NewKeys(db *pgxpool.Pool, keeper Keeper, owner string) *Keys {
	return &Keys{db: db, keeper: keeper, owner: owner, cache: map[slot]cached{}}
}

// Seal encrypts plain for the field, with its tenant's newest data key.
func (k *Keys) Seal(ctx context.Context, f Field, plain string) (string, error) {
	version, key, err := k.newest(ctx, f.Tenant)
	if err != nil {
		return "", err
	}
	return seal(key, version, f, []byte(plain))
}

// Open decrypts a value sealed for the field, with the data key it names.
func (k *Keys) Open(ctx context.Context, f Field, sealed string) (string, error) {
	version, body, err := parse(sealed)
	if err != nil {
		return "", err
	}
	key, err := k.key(ctx, f.Tenant, version)
	if err != nil {
		return "", err
	}
	plain, err := open(key, body, f)
	return string(plain), err
}

// Newest is the version of a tenant's data key that new values are sealed
// with, made the first time it's needed. It's read fresh, for a job that
// must know, and what it reads is what this copy seals with from now on.
func (k *Keys) Newest(ctx context.Context, tenant uuid.UUID) (int, error) {
	k.drop(slot{tenant, 0})
	version, _, err := k.newest(ctx, tenant)
	return version, err
}

func (k *Keys) newest(ctx context.Context, tenant uuid.UUID) (int, []byte, error) {
	if c, ok := k.cached(slot{tenant, 0}); ok {
		return c.version, c.key, nil
	}
	const newest = `SELECT version, root_key, wrapped FROM data_keys
		WHERE tenant_id = $1 ORDER BY version DESC LIMIT 1`
	version, key, err := k.unwrap(ctx, tenant, k.db.QueryRow(ctx, newest, tenant))
	if errors.Is(err, ErrNoKey) {
		if version, err = k.add(ctx, tenant, 1); err == nil {
			return k.newest(ctx, tenant)
		}
	}
	if err != nil {
		return 0, nil, err
	}
	k.put(slot{tenant, 0}, version, key)
	return version, key, nil
}

func (k *Keys) key(ctx context.Context, tenant uuid.UUID, version int) ([]byte, error) {
	if c, ok := k.cached(slot{tenant, version}); ok {
		return c.key, nil
	}
	const one = "SELECT version, root_key, wrapped FROM data_keys WHERE tenant_id = $1 AND version = $2"
	_, key, err := k.unwrap(ctx, tenant, k.db.QueryRow(ctx, one, tenant, version))
	if err != nil {
		return nil, err
	}
	k.put(slot{tenant, version}, version, key)
	return key, nil
}

// unwrap reads one data key's row, and has the keeper unwrap it.
func (k *Keys) unwrap(ctx context.Context, tenant uuid.UUID, row pgx.Row) (int, []byte, error) {
	var version int
	var w Wrapped
	err := row.Scan(&version, &w.Root, &w.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, ErrNoKey
	}
	if err != nil {
		return 0, nil, err
	}
	key, err := k.keeper.Unwrap(ctx, k.ownerOf(tenant, version), w)
	return version, key, err
}

// add makes a new data key, 32 random bytes, and stores it wrapped. Two
// copies that add the same version at once keep the first.
func (k *Keys) add(ctx context.Context, tenant uuid.UUID, version int) (int, error) {
	key := make([]byte, 32)
	rand.Read(key)
	w, err := k.keeper.Wrap(ctx, k.ownerOf(tenant, version), key)
	if err != nil {
		return 0, err
	}
	const add = `INSERT INTO data_keys (tenant_id, version, root_key, wrapped)
		VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`
	_, err = k.db.Exec(ctx, add, tenant, version, w.Root, w.Key)
	return version, err
}

// ownerOf binds a wrapped key to its row: a key moved to another tenant's
// row, or another version, doesn't unwrap.
func (k *Keys) ownerOf(tenant uuid.UUID, version int) string {
	return fmt.Sprintf("%s/%s/%d", k.owner, tenant, version)
}

func (k *Keys) cached(s slot) (cached, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	c, ok := k.cache[s]
	if !ok || time.Now().After(c.until) {
		return cached{}, false
	}
	return c, true
}

func (k *Keys) put(s slot, version int, key []byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.cache[s] = cached{version: version, key: key, until: time.Now().Add(keep)}
}

func (k *Keys) drop(s slot) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.cache, s)
}
