package identity

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Handler serves OrganizationService, the contract in organizations.proto.
type Handler struct {
	store Store
}

// NewHandler returns a Handler that keeps its organizations in store.
func NewHandler(store Store) *Handler {
	return &Handler{store: store}
}

// A slug goes in URLs: lowercase letters and digits, in groups joined by single dashes.
var slugRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// CreateOrganization checks the name and the slug, and stores a new organization.
func (h *Handler) CreateOrganization(
	ctx context.Context, req *identityv1.CreateOrganizationRequest,
) (*identityv1.CreateOrganizationResponse, error) {
	name, slug, err := validOrganization(req.GetName(), req.GetSlug())
	if err != nil {
		return nil, err
	}
	org := Organization{ID: uuid.NewV7(), Name: name, Slug: slug, CreatedAt: time.Now().UTC()}
	if err := h.store.Create(ctx, org); err != nil {
		return nil, coded(err)
	}
	return &identityv1.CreateOrganizationResponse{Organization: toProto(org)}, nil
}

// validOrganization checks an organization's name and slug, wherever one is created.
func validOrganization(name, slug string) (string, string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return "", "", invalid("name must be 1 to 100 characters")
	}
	if len(slug) < 3 || len(slug) > 40 || !slugRE.MatchString(slug) {
		return "", "", invalid("slug must be 3 to 40 lowercase letters, digits and single dashes")
	}
	return name, slug, nil
}

// GetOrganization returns one organization by its ID.
func (h *Handler) GetOrganization(
	ctx context.Context, req *identityv1.GetOrganizationRequest,
) (*identityv1.GetOrganizationResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	org, err := h.store.Get(ctx, id)
	if err != nil {
		return nil, coded(err)
	}
	return &identityv1.GetOrganizationResponse{Organization: toProto(org)}, nil
}

// invalid is an error the caller can fix: it says what's wrong with the request.
func invalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}

// coded gives an error from the store the code a caller can act on.
func coded(err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, ErrSlugTaken), errors.Is(err, ErrMemberExists), errors.Is(err, ErrEmailTaken),
		errors.Is(err, ErrRoleExists), errors.Is(err, ErrTwoFactorOn), errors.Is(err, ErrAccountExists):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, ErrNoSession), errors.Is(err, ErrBadLink), errors.Is(err, ErrNoMember),
		errors.Is(err, ErrNoRole), errors.Is(err, ErrNoInvitation), errors.Is(err, ErrNoUser),
		errors.Is(err, ErrNoSSO):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, ErrLastOwner), errors.Is(err, ErrRoleInUse), errors.Is(err, ErrNoSecret),
		errors.Is(err, ErrMove), errors.Is(err, ErrNotClosed):
		// The request is fine. The state it would leave behind isn't.
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, ErrNotInvited), errors.Is(err, ErrSSORequired):
		return connect.NewError(connect.CodePermissionDenied, err)
	case errors.Is(err, ErrBadCode), errors.Is(err, ErrNotStashed):
		return connect.NewError(connect.CodeUnauthenticated, err)
	case errors.Is(err, ErrConfirm):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, tenant.ErrNoTenant):
		return connect.NewError(connect.CodePermissionDenied, errors.New("this call needs a tenant"))
	}
	return err
}

func toProto(o Organization) *identityv1.Organization {
	return &identityv1.Organization{
		Id:        o.ID.String(),
		Name:      o.Name,
		Slug:      o.Slug,
		CreatedAt: timestamppb.New(o.CreatedAt),
	}
}
