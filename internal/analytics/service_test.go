package analytics

import (
	"log/slog"
	"testing"

	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/rpc/rpctest"
	"github.com/dev-marker/pulse/internal/platform/server"
)

// Every call refuses a caller with no token.
func TestEveryCallNeedsAToken(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	srv := server.New(log)
	opts := rpc.HandlerOptions(log, authn.NewVerifier(authn.Keys{}))
	Mount(srv, nil, opts)
	MountStaff(srv, nil, opts)
	rpctest.RequireToken(t, srv, "pulse.analytics.v1")
}

// Whoever may read monitors may read their reports, and nobody else may.
// Pulse's own numbers are in no role at all: only staff may read them.
func TestPermissionMatrix(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	signer := authn.NewSigner(authn.NewKey())
	srv := server.New(log)
	opts := rpc.HandlerOptions(log, authn.NewVerifier(signer.Keys()))
	Mount(srv, NewHandler(newStore(t), plan{"pro", 365}), opts)
	MountStaff(srv, NewStaff(newStore(t)), opts)
	rpctest.Matrix(t, srv, signer, "pulse.analytics.v1")
}
