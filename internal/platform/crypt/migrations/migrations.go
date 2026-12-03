// Package migrations is the schema of a service's keys database: the same for every
// service that seals anything.
package migrations

import "embed"

// FS is every migration, compiled into the binary.
//
//go:embed *.sql
var FS embed.FS
