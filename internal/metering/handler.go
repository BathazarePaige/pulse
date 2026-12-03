package metering

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"

	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/gen/pulse/metering/v1/meteringv1connect"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// The longest range one call may ask for.
const maxRange = 400 * 24 * time.Hour

// Handler serves MeteringService, the contract in metering.proto.
type Handler struct {
	store *Store
}

// NewHandler returns a Handler that reads through store.
func NewHandler(store *Store) *Handler {
	return &Handler{store: store}
}

// Mount serves metering's contract on srv, behind opts.
func Mount(srv *server.Server, metering *Handler, opts connect.HandlerOption) {
	srv.Handle(meteringv1connect.NewMeteringServiceHandler(metering, opts))
}

// GetUsage returns what the calling organization used, per meter.
func (h *Handler) GetUsage(
	ctx context.Context, req *meteringv1.GetUsageRequest,
) (*meteringv1.GetUsageResponse, error) {
	// Usage is kept by the hour, so the range starts at the hour that holds from.
	from, to := req.GetFrom().AsTime().Truncate(time.Hour), req.GetTo().AsTime()
	switch {
	case req.GetFrom() == nil || req.GetTo() == nil || !from.Before(to):
		return nil, invalid("from must come before to")
	case to.Sub(from) > maxRange:
		return nil, invalid("a range is at most 400 days")
	}
	meters, err := h.store.Usage(ctx, from, to, req.GetGrain())
	switch {
	case errors.Is(err, ErrGrain):
		return nil, invalid(err.Error())
	case errors.Is(err, tenant.ErrNoTenant):
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this call needs a tenant"))
	case err != nil:
		return nil, err
	}
	return &meteringv1.GetUsageResponse{Meters: meters}, nil
}

func invalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}
