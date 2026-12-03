package entitlements

import (
	"connectrpc.com/connect"

	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/internal/platform/server"
)

// Mount serves entitlements' whole contract on srv, behind opts.
func Mount(srv *server.Server, entitlements *Handler, flags *FlagHandler, opts connect.HandlerOption) {
	srv.Handle(entitlementsv1connect.NewEntitlementServiceHandler(entitlements, opts))
	srv.Handle(entitlementsv1connect.NewFlagServiceHandler(flags, opts))
}
