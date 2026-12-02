package monitor

import (
	"connectrpc.com/connect"

	"github.com/dev-marker/pulse/gen/pulse/monitor/v1/monitorv1connect"
	"github.com/dev-marker/pulse/internal/platform/server"
)

// Mount serves monitor's whole contract on srv, behind opts.
func Mount(srv *server.Server, monitors *Handler, opts connect.HandlerOption) {
	srv.Handle(monitorv1connect.NewMonitorServiceHandler(monitors, opts))
}
