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
	rpctest.RequireToken(t, srv, "pulse.identity.v1")
}

// Every call says who may make it, and every role gets what the contracts say:
// no more, and no less. This time the handlers are real, on the real database,
// because a call that's allowed runs.
func TestPermissionMatrix(t *testing.T) {
	auth, mail := newAuth(t)
	log := slog.New(slog.DiscardHandler)
	members := NewMemberHandler(auth.store, mail, log, "http://pulse.test")
	signer := authn.NewSigner(authn.NewKey())
	srv := server.New(log)
	opts := rpc.HandlerOptions(log, authn.NewVerifier(signer.Keys()))
	sso := NewSSOHandler(auth, true, everything{})
	keys := NewAPIKeyHandler(auth.store)
	life := NewLifecycleHandler(auth.store, nil)
	exports := NewExportHandler(auth.store)
	Mount(srv, auth.store, members, NewRoleHandler(auth.store), auth, sso, keys, life, exports, opts)
	rpctest.Matrix(t, srv, signer, "pulse.identity.v1")
}
