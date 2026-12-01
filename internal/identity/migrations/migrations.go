// Package migrations holds identity's schema, one numbered SQL file per change.
package migrations

import "embed"

// FS is every migration, compiled into the binary.
//
//go:embed *.sql
var FS embed.FS
