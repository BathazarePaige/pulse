package billing

import (
	"connectrpc.com/connect"

	"github.com/dev-marker/pulse/gen/pulse/billing/v1/billingv1connect"
	"github.com/dev-marker/pulse/internal/platform/server"
)

// Mount serves billing's whole contract on srv, behind opts.
func Mount(srv *server.Server, billing *Handler, opts connect.HandlerOption) {
	srv.Handle(billingv1connect.NewBillingServiceHandler(billing, opts))
}
