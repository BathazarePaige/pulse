// Package crypttest gives tests a service's real keys database, and a keeper
// with root keys made for tests.
package crypttest

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/crypt/migrations"
	"github.com/dev-marker/pulse/internal/platform/postgres"
)

// Two root keys for tests. The keys databases outlive a test run, and a
// laptop's stack shares them, so R1 is the development root key that config
// gives a laptop, and R2 is a second one that only tests use.
const (
	R1 = "r1:YSByb290IGtleSBmb3IgbGFwdG9wcywgbm90IHByb2Q="
	R2 = "test2:dGhlIHJvb3Qga2V5IHRoYXQgdGVzdHMgdXNlLCByMiE="
)

// Keys returns the data keys of service, in its keys database, with a keeper
// that holds roots, the first one current: R1 and R2 when none are given.
// Each call is a copy of the service with nothing in its memory, and every
// copy in a test binary shares one pool.
func Keys(t testing.TB, service string, roots ...string) *crypt.Keys {
	t.Helper()
	return crypt.NewKeys(pool(t, service), Keeper(t, roots...), service)
}

var (
	mu    sync.Mutex
	pools = map[string]*pgxpool.Pool{}
)

// pool is the keys database of service, migrated, opened once.
func pool(t testing.TB, service string) *pgxpool.Pool {
	t.Helper()
	mu.Lock()
	defer mu.Unlock()
	if db, ok := pools[service]; ok {
		return db
	}
	cfg, err := config.Load(service+"_keys", "", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	db, err := postgres.Open(context.Background(), cfg.DatabaseURL, service+"-keys-test")
	if err != nil {
		t.Skip("no Postgres on localhost:5432, make up starts one")
	}
	if _, err := postgres.Migrate(t.Context(), cfg.MigrateURL, migrations.FS); err != nil {
		t.Fatal(err)
	}
	pools[service] = db
	return db
}

// Keeper returns a local keeper with roots, the first one current, or with
// R1 current and R2 beside it.
func Keeper(t testing.TB, roots ...string) *crypt.Local {
	t.Helper()
	if len(roots) == 0 {
		roots = []string{R1, R2}
	}
	spec := strings.Join(roots, ",")
	keeper, err := crypt.NewLocal(spec)
	if err != nil {
		t.Fatal(err)
	}
	return keeper
}
