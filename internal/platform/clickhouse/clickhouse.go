// Package clickhouse opens a service's connection to ClickHouse, Pulse's
// analytics store, and brings its tables up to date.
package clickhouse

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/pressly/goose/v3"
)

// Open connects to the ClickHouse at url, and checks that it answers.
func Open(ctx context.Context, url string) (driver.Conn, error) {
	opts, err := ch.ParseDSN(url)
	if err != nil {
		return nil, fmt.Errorf("clickhouse url: %w", err)
	}
	opts.DialTimeout = 3 * time.Second
	opts.MaxOpenConns = 8
	conn, err := ch.Open(opts)
	if err != nil {
		return nil, err
	}
	if err := conn.Ping(ctx); err != nil {
		conn.Close()
		return nil, fmt.Errorf("clickhouse: %w", err)
	}
	return conn, nil
}

// Migrate applies the migrations the store at url hasn't seen yet, in order,
// and returns the names of the ones it ran. It's postgres.Migrate, for
// ClickHouse: goose keeps the versions in a table of its own.
func Migrate(ctx context.Context, url string, migrations fs.FS) ([]string, error) {
	db, err := sql.Open("clickhouse", url)
	if err != nil {
		return nil, fmt.Errorf("clickhouse url: %w", err)
	}
	defer db.Close()

	provider, err := goose.NewProvider(goose.DialectClickHouse, db, migrations)
	if err != nil {
		return nil, err
	}
	results, err := provider.Up(ctx)
	var applied []string
	for _, r := range results {
		if r.Error == nil {
			applied = append(applied, r.Source.Path)
		}
	}
	return applied, err
}
