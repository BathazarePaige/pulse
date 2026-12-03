// Package pgtest gives integration tests a real database: the Compose Postgres,
// migrated, and reached the way the running service reaches it.
package pgtest

import (
	"io/fs"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/postgres"
)

// Open returns a pool that is logged in as the service's app role, after applying its
// migrations as the owner role. Without Postgres it skips the test, and says why.
func Open(t testing.TB, service string, migrations fs.FS) *pgxpool.Pool {
	t.Helper()
	cfg, err := config.Load(service, "", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	pool, err := postgres.Open(t.Context(), cfg.DatabaseURL, service+"-test")
	if err != nil {
		t.Skip("no Postgres on localhost:5432, make up starts one")
	}
	t.Cleanup(pool.Close)
	if _, err := postgres.Migrate(t.Context(), cfg.MigrateURL, migrations); err != nil {
		t.Fatal(err)
	}
	return pool
}
