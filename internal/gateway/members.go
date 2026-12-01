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

func (a *API) addMember(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	// The organization comes from the URL, and we believe it. Not for long.
	req := &identityv1.AddMemberRequest{OrganizationId: r.PathValue("org"), Email: in.Email, Role: in.Role}
	res, err := a.members.AddMember(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusCreated, publicMember(res.GetMember()))
}

func (a *API) listMembers(w http.ResponseWriter, r *http.Request) {
	req := &identityv1.ListMembersRequest{OrganizationId: r.PathValue("org")}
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
