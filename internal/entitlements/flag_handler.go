package entitlements

import (
	"context"
	"strings"
	"uuid"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

// FlagHandler serves FlagService, the contract in flags.proto.
type FlagHandler struct {
	store *Store
}

// NewFlagHandler returns a FlagHandler that reads and writes through store.
func NewFlagHandler(store *Store) *FlagHandler {
	return &FlagHandler{store: store}
}

// ListFlags returns every flag, as it is right now.
func (h *FlagHandler) ListFlags(
	ctx context.Context, _ *entitlementsv1.ListFlagsRequest,
) (*entitlementsv1.ListFlagsResponse, error) {
	flags, err := h.store.Flags(ctx)
	if err != nil {
		return nil, err
	}
	return &entitlementsv1.ListFlagsResponse{Flags: flags}, nil
}

// SetFlag changes one flag, and says who changed it, and why.
func (h *FlagHandler) SetFlag(
	ctx context.Context, req *entitlementsv1.SetFlagRequest,
) (*entitlementsv1.SetFlagResponse, error) {
	switch {
	case req.GetPercent() < 0 || req.GetPercent() > 100:
		return nil, invalid("percent must be between 0 and 100")
	case strings.TrimSpace(req.GetReason()) == "":
		return nil, invalid("reason is required: why this change, now")
	}
	on, err := orgs(req.GetAlwaysOn())
	if err != nil {
		return nil, err
	}
	off, err := orgs(req.GetAlwaysOff())
	if err != nil {
		return nil, err
	}
	who, _ := authn.From(ctx)
	flag, err := h.store.SetFlag(ctx, FlagChange{
		Key: req.GetKey(), Enabled: req.GetEnabled(), Percent: req.GetPercent(),
		AlwaysOn: on, AlwaysOff: off, By: who.Subject, Reason: req.GetReason(),
	})
	if err != nil {
		return nil, coded(err)
	}
	return &entitlementsv1.SetFlagResponse{Flag: flag}, nil
}

// orgs reads a list of organization IDs.
func orgs(ids []string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		org, err := uuid.Parse(id)
		if err != nil {
			return nil, invalid("an organization must be a UUID: " + id)
		}
		out = append(out, org)
	}
	return out, nil
}
