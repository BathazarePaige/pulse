package gateway

import (
	"net/http"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
)

// role is the public JSON for a role. A built-in role has no ID.
type role struct {
	ID          string   `json:"id,omitempty"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
	BuiltIn     bool     `json:"built_in"`
}

func publicRole(r *identityv1.Role) role {
	return role{ID: r.GetId(), Name: r.GetName(), Permissions: r.GetPermissions(), BuiltIn: r.GetBuiltIn()}
}

func (a *API) listRoles(w http.ResponseWriter, r *http.Request) {
	res, err := a.roles.ListRoles(r.Context(), &identityv1.ListRolesRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	roles := make([]role, 0, len(res.GetRoles()))
	for _, r := range res.GetRoles() {
		roles = append(roles, publicRole(r))
	}
	respond(w, http.StatusOK, map[string]any{"roles": roles})
}

func (a *API) createRole(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        string   `json:"name"`
		Permissions []string `json:"permissions"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	req := &identityv1.CreateRoleRequest{Name: in.Name, Permissions: in.Permissions}
	res, err := a.roles.CreateRole(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusCreated, publicRole(res.GetRole()))
}

func (a *API) updateRole(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Permissions []string `json:"permissions"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	req := &identityv1.UpdateRoleRequest{Id: r.PathValue("id"), Permissions: in.Permissions}
	res, err := a.roles.UpdateRole(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicRole(res.GetRole()))
}

func (a *API) deleteRole(w http.ResponseWriter, r *http.Request) {
	req := &identityv1.DeleteRoleRequest{Id: r.PathValue("id")}
	if _, err := a.roles.DeleteRole(r.Context(), req); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
