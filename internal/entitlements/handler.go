package entitlements

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Handler serves EntitlementService, the contract in entitlements.proto.
type Handler struct {
	store *Store
}

// NewHandler returns a Handler that reads and writes through store.
func NewHandler(store *Store) *Handler {
	return &Handler{store: store}
}

// GetEntitlements returns what the calling organization may do right now.
func (h *Handler) GetEntitlements(
	ctx context.Context, _ *entitlementsv1.GetEntitlementsRequest,
) (*entitlementsv1.GetEntitlementsResponse, error) {
	set, err := h.store.Resolve(ctx)
	if err != nil {
		return nil, coded(err)
	}
	return &entitlementsv1.GetEntitlementsResponse{Entitlements: set.Proto()}, nil
}

// SetOverride gives the calling organization a value of its own for one key,
// for a while, and says who gave it, and why.
func (h *Handler) SetOverride(
	ctx context.Context, req *entitlementsv1.SetOverrideRequest,
) (*entitlementsv1.SetOverrideResponse, error) {
	expires := req.GetExpiresAt().AsTime()
	switch {
	case req.GetValue() < 0:
		return nil, invalid("value must not be negative")
	case strings.TrimSpace(req.GetReason()) == "":
		return nil, invalid("reason is required: who promised what")
	case !expires.After(time.Now()):
		return nil, invalid("expires_at must be in the future")
	}
	who, _ := authn.From(ctx)
	set, err := h.store.SetOverride(ctx, Override{
		Key: req.GetKey(), Value: req.GetValue(), Reason: req.GetReason(), GrantedBy: who.Subject,
		Expires: expires,
	})
	if err != nil {
		return nil, coded(err)
	}
	return &entitlementsv1.SetOverrideResponse{Entitlements: set.Proto()}, nil
}

func invalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}

// coded gives an error from the store the code a caller can act on.
func coded(err error) error {
	switch {
	case errors.Is(err, ErrNotOverridable):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, ErrNoFlag):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, tenant.ErrNoTenant):
		return connect.NewError(connect.CodePermissionDenied, errors.New("this call needs a tenant"))
	}
	return err
}
