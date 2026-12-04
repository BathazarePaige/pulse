package entitlements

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
	Mount(srv, nil, nil, rpc.HandlerOptions(log, authn.NewVerifier(authn.Keys{})))
	rpctest.RequireToken(t, srv, "pulse.entitlements.v1")
}

// Every role reads its own organization's set, and none may override it.
func TestPermissionMatrix(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	signer, staff := authn.NewSigner(authn.NewKey()), authn.NewStaffSigner(authn.NewKey())
	srv := server.New(log)
	store := newStore(t)
	opts := rpc.HandlerOptions(log, authn.NewVerifier(signer.Keys()).WithStaff(staff.Keys()))
	Mount(srv, NewHandler(store), NewFlagHandler(store), opts)
	rpctest.Matrix(t, srv, signer, "pulse.entitlements.v1")
	rpctest.StaffMatrix(t, srv, staff, "pulse.entitlements.v1")
}

// Only the prober and admin may read every flag: every other service is
// refused, and so is a stranger who signs as the prober with a key of its own.
func TestWhoMayCall(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	services := rpctest.Services()
	srv := server.New(log)
	tokens := authn.NewVerifier(authn.Keys{}).WithCallers(rpctest.Trusting(services))
	opts := rpc.HandlerOptions(log, tokens)
	Mount(srv, nil, NewFlagHandler(newStore(t)), opts)
	rpctest.Callers(t, srv, services, "pulse.entitlements.v1")
}
