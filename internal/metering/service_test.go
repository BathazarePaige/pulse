package metering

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
	Mount(srv, nil, rpc.HandlerOptions(log, authn.NewVerifier(authn.Keys{})))
	rpctest.RequireToken(t, srv, "pulse.metering.v1")
}

// Every built-in role may read its organization's usage, and nobody else may.
func TestPermissionMatrix(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	signer := authn.NewSigner(authn.NewKey())
	srv := server.New(log)
	Mount(srv, NewHandler(newStore(t), nil), rpc.HandlerOptions(log, authn.NewVerifier(signer.Keys())))
	rpctest.Matrix(t, srv, signer, "pulse.metering.v1")
}
