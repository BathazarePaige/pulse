package identity

import (
	"log/slog"
	"testing"

	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/rpc/rpctest"
	"github.com/dev-marker/pulse/internal/platform/server"
)

// Every call identity offers must refuse a caller with no token. The stores are nil
// on purpose: a call that gets as far as a store has already gone too far.
func TestEveryCallNeedsAToken(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	srv := server.New(log)
	opts := rpc.HandlerOptions(log, authn.NewVerifier(authn.Keys{}))
	Mount(srv, nil, nil, nil, nil, nil, nil, nil, nil, opts)
	MountStaff(srv, nil, opts)
	rpctest.RequireToken(t, srv, "pulse.identity.v1")
}

// Every call says who may make it, and every role gets what the contracts say:
// no more, and no less. This time the handlers are real, on the real database,
// because a call that's allowed runs.
func TestPermissionMatrix(t *testing.T) {
	auth, mail := newAuth(t)
	log := slog.New(slog.DiscardHandler)
	members := NewMemberHandler(auth.store, mail, log, "http://pulse.test")
	signer, staff := authn.NewSigner(authn.NewKey()), authn.NewStaffSigner(authn.NewKey())
	srv := server.New(log)
	opts := rpc.HandlerOptions(log, authn.NewVerifier(signer.Keys()).WithStaff(staff.Keys()))
	sso := NewSSOHandler(auth, true, everything{})
	keys := NewAPIKeyHandler(auth.store)
	life := NewLifecycleHandler(auth.store, nil)
	exports := NewExportHandler(auth.store)
	Mount(srv, auth.store, members, NewRoleHandler(auth.store), auth, sso, keys, life, exports, opts)
	MountStaff(srv, NewStaffHandler(auth.store), opts)
	rpctest.Matrix(t, srv, signer, "pulse.identity.v1")
	rpctest.StaffMatrix(t, srv, staff, "pulse.identity.v1")
}

// Only the gateway may ask whose an API key is: every other service is
// refused, and so is a stranger who signs as the gateway with a key of its own.
func TestWhoMayCall(t *testing.T) {
	auth, _ := newAuth(t)
	log := slog.New(slog.DiscardHandler)
	services := rpctest.Services()
	srv := server.New(log)
	tokens := authn.NewVerifier(authn.Keys{}).WithCallers(rpctest.Trusting(services))
	opts := rpc.HandlerOptions(log, tokens)
	Mount(srv, auth.store, nil, nil, auth, nil, NewAPIKeyHandler(auth.store), nil, nil, opts)
	rpctest.Callers(t, srv, services, "pulse.identity.v1")
}
