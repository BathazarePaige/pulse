package entitlements

import (
	"log/slog"
	"testing"

	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/rpc/rpctest"
	"github.com/dev-marker/pulse/internal/platform/server"
)

// Every call refuses a caller with no token, even the open one.
func TestEveryCallNeedsAToken(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	srv := server.New(log)
	Mount(srv, nil, nil, rpc.HandlerOptions(log, authn.NewVerifier(authn.Keys{})))
	rpctest.RequireToken(t, srv, "pulse.entitlements.v1", "/pulse.entitlements.v1.FlagService/ListFlags")
}

// Every role reads its own organization's set, and none may override it.
func TestPermissionMatrix(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	signer := authn.NewSigner(authn.NewKey())
	srv := server.New(log)
	store, opts := newStore(t), rpc.HandlerOptions(log, authn.NewVerifier(signer.Keys()))
	Mount(srv, NewHandler(store), NewFlagHandler(store), opts)
	rpctest.Matrix(t, srv, signer, "pulse.entitlements.v1")
}
