// Package pgmigrations holds metering's tables in Postgres: what it has to
// remember and change. Its usage is in ClickHouse, in package migrations.
package pgmigrations

import "embed"

// FS is every migration, compiled into the binary.
//
//go:embed *.sql
var FS embed.FS
