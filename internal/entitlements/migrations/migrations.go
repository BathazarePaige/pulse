// Package migrations holds entitlements' schema, one numbered SQL file per change.
package migrations

import "embed"

// FS is every migration, compiled into the binary.
//
//go:embed *.sql
var FS embed.FS
