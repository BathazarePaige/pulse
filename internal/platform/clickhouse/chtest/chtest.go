// Package chtest gives integration tests the Compose ClickHouse, migrated, and
// reached the way the running service reaches it.
package chtest

import (
	"io/fs"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/dev-marker/pulse/internal/platform/clickhouse"
	"github.com/dev-marker/pulse/internal/platform/config"
)

// Open returns a connection logged in as the service's own user, after
// applying its migrations as the owner. Without ClickHouse it skips the test,
// and says why.
func Open(t *testing.T, service string, migrations fs.FS) driver.Conn {
	t.Helper()
	cfg, err := config.Load(service, "", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	conn, err := clickhouse.Open(t.Context(), cfg.ClickHouseURL)
	if err != nil {
		t.Skip("no ClickHouse on localhost:9000, make up starts one")
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := clickhouse.Migrate(t.Context(), cfg.ClickHouseOwner, migrations); err != nil {
		t.Fatal(err)
	}
	return conn
}
