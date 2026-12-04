// Package migrations holds analytics' tables in ClickHouse, one numbered SQL
// file per change.
package migrations

import "embed"

// FS is every migration, compiled into the binary.
//
//go:embed *.sql
var FS embed.FS
