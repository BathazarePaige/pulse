package identity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

// inviteTTL is how long the link in an invitation works.
const inviteTTL = 7 * 24 * time.Hour

// A Member is one person in an organization, and the role they have there.
type Member struct {
	ID          uuid.UUID
	Email       string
	UserID      *uuid.UUID
	CreatedAt   time.Time
	Role        string   // the role's name
	Permissions []string // what the role lets them do
}

// An Invitation is a seat that's waiting for somebody to accept it.
type Invitation struct {
	ID        uuid.UUID
	Email     string
	ExpiresAt time.Time
	Role      string
	InvitedBy string // the email of whoever sent it
}

// What the member calls can say went wrong.
var (
	ErrMemberExists = errors.New("that address is already a member")
	ErrNoMember     = errors.New("no such member")
	ErrNoInvitation = errors.New("no such invitation")
	ErrLastOwner    = errors.New("an organization keeps at least one owner")
)

// MemberHandler serves MemberService, the contract in members.proto.
type MemberHandler struct {
	store   *PostgresStore
	mailer  Mailer
	log     *slog.Logger
	baseURL string // where the link in an invitation points
}

// NewMemberHandler returns a MemberHandler. Links in its emails start with baseURL.
func NewMemberHandler(store *PostgresStore, mailer Mailer, log *slog.Logger, baseURL string) *MemberHandler {
	return &MemberHandler{store: store, mailer: mailer, log: log, baseURL: baseURL}
}

// mayGive refuses to hand out, change or take away a role that can do more than
// the caller can. Without it, anybody who may invite could invite an owner.
func mayGive(ctx context.Context, permissions []string) error {
	if who, _ := authn.From(ctx); !authz.Covers(who.Permissions, permissions) {
		err := errors.New("that role can do more than yours")
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	return nil
}

// ListMembers returns the organization's members, oldest first.
func (h *MemberHandler) ListMembers(
	ctx context.Context, req *identityv1.ListMembersRequest,
) (*identityv1.ListMembersResponse, error) {
	members, err := h.store.ListMembers(ctx)
	if err != nil {
		return nil, coded(err)
	}
	res := &identityv1.ListMembersResponse{}
	for _, m := range members {
		res.Members = append(res.Members, memberToProto(m))
	}
	return res, nil
}

// InviteMember stores an invitation, and emails its link to the address.
func (h *MemberHandler) InviteMember(
	ctx context.Context, req *identityv1.InviteMemberRequest,
) (*identityv1.InviteMemberResponse, error) {
	addr, err := mail.ParseAddress(req.GetEmail())
	if err != nil || addr.Name != "" {
		return nil, invalid("email must be an address like ada@example.com")
	}
	role, err := h.store.Role(ctx, req.GetRole())
	if err != nil {
		return nil, coded(err)
	}
	if err := mayGive(ctx, role.Permissions); err != nil {
		return nil, err
	}
	who, _ := authn.From(ctx)
	inviter, err := uuid.Parse(who.Subject)
	if err != nil {
		return nil, invalid("an invitation comes from a user")
	}
	token, hash := newToken()
	email, expires := strings.ToLower(addr.Address), time.Now().Add(inviteTTL)
	inv, org, err := h.store.Invite(ctx, email, role, hash, inviter, expires)
	if err != nil {
		return nil, coded(err)
	}
	_, err = h.mailer.SendAccountEmail(ctx, &notifyv1.SendAccountEmailRequest{
		Kind: notifyv1.AccountEmail_ACCOUNT_EMAIL_INVITE, To: email, ExpiresAt: timestamppb.New(expires),
		Link:         fmt.Sprintf("%s/join?org=%s&token=%s", h.baseURL, org.Slug, token),
		Organization: org.Name, InvitedBy: inv.InvitedBy,
	})
	if err != nil {
		// The invitation is stored. Inviting the address again sends a new link.
		h.log.ErrorContext(ctx, "invitation email not sent", "invitation", inv.ID, "err", err)
		err = errors.New("the invitation email couldn't be sent, invite them again")
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	return &identityv1.InviteMemberResponse{Invitation: invitationToProto(inv)}, nil
}

// ListInvitations returns the invitations that are still waiting, oldest first.
func (h *MemberHandler) ListInvitations(
	ctx context.Context, req *identityv1.ListInvitationsRequest,
) (*identityv1.ListInvitationsResponse, error) {
	invitations, err := h.store.ListInvitations(ctx)
	if err != nil {
		return nil, coded(err)
	}
	res := &identityv1.ListInvitationsResponse{}
	for _, inv := range invitations {
		res.Invitations = append(res.Invitations, invitationToProto(inv))
	}
	return res, nil
}

// RevokeInvitation takes an invitation back. Its link stops working.
func (h *MemberHandler) RevokeInvitation(
	ctx context.Context, req *identityv1.RevokeInvitationRequest,
) (*identityv1.RevokeInvitationResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	if err := h.store.RevokeInvitation(ctx, id); err != nil {
		return nil, coded(err)
	}
	return &identityv1.RevokeInvitationResponse{}, nil
}

// ChangeRole gives a member another role.
func (h *MemberHandler) ChangeRole(
	ctx context.Context, req *identityv1.ChangeRoleRequest,
) (*identityv1.ChangeRoleResponse, error) {
	id, err := uuid.Parse(req.GetMemberId())
	if err != nil {
		return nil, invalid("member_id must be a UUID")
	}
	role, err := h.store.Role(ctx, req.GetRole())
	if err != nil {
		return nil, coded(err)
	}
	member, err := h.store.Member(ctx, id)
	if err != nil {
		return nil, coded(err)
	}
	// The caller must cover the role the member has, and the one they'd get.
	if err := mayGive(ctx, append(member.Permissions, role.Permissions...)); err != nil {
		return nil, err
	}
	if member, err = h.store.ChangeRole(ctx, id, role); err != nil {
		return nil, coded(err)
	}
	return &identityv1.ChangeRoleResponse{Member: memberToProto(member)}, nil
}

// RemoveMember takes somebody off the team, and ends their sessions in it.
func (h *MemberHandler) RemoveMember(
	ctx context.Context, req *identityv1.RemoveMemberRequest,
) (*identityv1.RemoveMemberResponse, error) {
	id, err := uuid.Parse(req.GetMemberId())
	if err != nil {
		return nil, invalid("member_id must be a UUID")
	}
	member, err := h.store.Member(ctx, id)
	if err != nil {
		return nil, coded(err)
	}
	if err := mayGive(ctx, member.Permissions); err != nil {
		return nil, err
	}
	if err := h.store.RemoveMember(ctx, id); err != nil {
		return nil, coded(err)
	}
	return &identityv1.RemoveMemberResponse{}, nil
}

func memberToProto(m Member) *identityv1.Member {
	return &identityv1.Member{
		Id:        m.ID.String(),
		Email:     m.Email,
		Role:      m.Role,
		CreatedAt: timestamppb.New(m.CreatedAt),
	}
}

func invitationToProto(inv Invitation) *identityv1.Invitation {
	return &identityv1.Invitation{
		Id:        inv.ID.String(),
		Email:     inv.Email,
		Role:      inv.Role,
		InvitedBy: inv.InvitedBy,
		ExpiresAt: timestamppb.New(inv.ExpiresAt),
	}
}
