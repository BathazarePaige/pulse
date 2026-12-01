package identity

import (
	"context"
	"errors"
	"net/mail"
	"slices"
	"strings"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A Member is one person in an organization. There's no login yet, so today a member
// is an email with a role. Sign-up links real users to it later.
type Member struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	Email     string
	Role      string
	CreatedAt time.Time
}

// ErrMemberExists means the organization already has a member with that email.
var ErrMemberExists = errors.New("member already exists")

// The roles a member can have. Permissions come with them later.
var roles = []string{"owner", "admin", "member"}

// A MemberStore keeps members. The tenant is never a parameter: it comes from the context.
type MemberStore interface {
	AddMember(ctx context.Context, email, role string) (Member, error)
	ListMembers(ctx context.Context) ([]Member, error)
}

// MemberHandler serves MemberService, the contract in members.proto.
type MemberHandler struct {
	store MemberStore
}

// NewMemberHandler returns a MemberHandler that keeps its members in store.
func NewMemberHandler(store MemberStore) *MemberHandler {
	return &MemberHandler{store: store}
}

// AddMember checks the email and the role, and adds a member to the organization.
func (h *MemberHandler) AddMember(
	ctx context.Context, req *identityv1.AddMemberRequest,
) (*identityv1.AddMemberResponse, error) {
	org, err := uuid.Parse(req.GetOrganizationId())
	if err != nil {
		return nil, invalid("organization_id must be a UUID")
	}
	addr, err := mail.ParseAddress(req.GetEmail())
	if err != nil || addr.Name != "" {
		return nil, invalid("email must be an address like ada@example.com")
	}
	if !slices.Contains(roles, req.GetRole()) {
		return nil, invalid("role must be owner, admin or member")
	}
	m, err := h.store.AddMember(tenant.With(ctx, org), strings.ToLower(addr.Address), req.GetRole())
	if err != nil {
		return nil, coded(err)
	}
	return &identityv1.AddMemberResponse{Member: memberToProto(m)}, nil
}

// ListMembers returns the organization's members, oldest first.
func (h *MemberHandler) ListMembers(
	ctx context.Context, req *identityv1.ListMembersRequest,
) (*identityv1.ListMembersResponse, error) {
	org, err := uuid.Parse(req.GetOrganizationId())
	if err != nil {
		return nil, invalid("organization_id must be a UUID")
	}
	members, err := h.store.ListMembers(tenant.With(ctx, org))
	if err != nil {
		return nil, coded(err)
	}
	res := &identityv1.ListMembersResponse{}
	for _, m := range members {
		res.Members = append(res.Members, memberToProto(m))
	}
	return res, nil
}

func memberToProto(m Member) *identityv1.Member {
	return &identityv1.Member{
		Id:        m.ID.String(),
		Email:     m.Email,
		Role:      m.Role,
		CreatedAt: timestamppb.New(m.CreatedAt),
	}
}
