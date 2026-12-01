package gateway

import (
	"net/http"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
)

// member is the public JSON for one member of an organization.
type member struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

func publicMember(m *identityv1.Member) member {
	return member{
		ID: m.GetId(), Email: m.GetEmail(), Role: m.GetRole(), CreatedAt: m.GetCreatedAt().AsTime(),
	}
}

// invitation is the public JSON for an invitation. Its link isn't in it: that
// goes to the invited address, and to nobody else.
type invitation struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	InvitedBy string    `json:"invited_by"`
	ExpiresAt time.Time `json:"expires_at"`
}

func publicInvitation(i *identityv1.Invitation) invitation {
	return invitation{
		ID: i.GetId(), Email: i.GetEmail(), Role: i.GetRole(), InvitedBy: i.GetInvitedBy(),
		ExpiresAt: i.GetExpiresAt().AsTime(),
	}
}

func (a *API) listMembers(w http.ResponseWriter, r *http.Request) {
	req := &identityv1.ListMembersRequest{}
	res, err := a.members.ListMembers(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	members := make([]member, 0, len(res.GetMembers()))
	for _, m := range res.GetMembers() {
		members = append(members, publicMember(m))
	}
	respond(w, http.StatusOK, map[string]any{"members": members})
}

func (a *API) changeRole(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Role string `json:"role"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	req := &identityv1.ChangeRoleRequest{MemberId: r.PathValue("id"), Role: in.Role}
	res, err := a.members.ChangeRole(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicMember(res.GetMember()))
}

func (a *API) removeMember(w http.ResponseWriter, r *http.Request) {
	req := &identityv1.RemoveMemberRequest{MemberId: r.PathValue("id")}
	if _, err := a.members.RemoveMember(r.Context(), req); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) invite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	req := &identityv1.InviteMemberRequest{Email: in.Email, Role: in.Role}
	res, err := a.members.InviteMember(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusCreated, publicInvitation(res.GetInvitation()))
}

func (a *API) listInvitations(w http.ResponseWriter, r *http.Request) {
	req := &identityv1.ListInvitationsRequest{}
	res, err := a.members.ListInvitations(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	invitations := make([]invitation, 0, len(res.GetInvitations()))
	for _, i := range res.GetInvitations() {
		invitations = append(invitations, publicInvitation(i))
	}
	respond(w, http.StatusOK, map[string]any{"invitations": invitations})
}

func (a *API) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	req := &identityv1.RevokeInvitationRequest{Id: r.PathValue("id")}
	if _, err := a.members.RevokeInvitation(r.Context(), req); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// acceptInvitation answers 201 with a session cookie when the invitation made
// a new account, and 204 when the caller already had one.
func (a *API) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Organization string `json:"organization"`
		Token        string `json:"token"`
		Password     string `json:"password"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.auth.AcceptInvitation(r.Context(), &identityv1.AcceptInvitationRequest{
		OrganizationSlug: in.Organization, Token: in.Token, Password: in.Password,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if res.GetSession() == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	a.started(w, http.StatusCreated, res.GetSession())
}
