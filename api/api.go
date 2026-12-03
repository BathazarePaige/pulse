// Package api is Pulse's public contract: the OpenAPI document, and the Go
// types and server interface generated from it.
package api

import _ "embed"

// OpenAPI is the contract itself, as the gateway serves it.
//
//go:embed openapi.yaml
var OpenAPI []byte
