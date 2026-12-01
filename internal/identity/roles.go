package identity

import (
	"context"
	"errors"
	"slices"
	"uuid"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

// A Role is a named set of permissions. A built-in role has no ID, because it
// isn't a row: its permissions come from the authz package.
type Role struct {
	ID          *uuid.UUID
	Name        string
	Permissions []string
}

// columns is how a role is written on a member or an invitation: a built-in
// role by its name, and one of the organization's own by its ID.
func (r Role) columns() (name *string, id *uuid.UUID) {
	if r.ID == nil {
		return &r.Name, nil
	}
	return nil, r.ID
}

// permissionsOf returns what a role may do. custom is the permissions in the
// role's row, and it's only used for a role that isn't built in.
func permissionsOf(role string, custom []string) []string {
	if perms, ok := authz.BuiltIn(role); ok {
		return perms
	}
	return custom
}

// What the role calls can say went wrong.
var (
	ErrNoRole     = errors.New("no such role")
	ErrRoleExists = errors.New("a role with that name already exists")
	ErrRoleInUse  = errors.New("a member or an invitation still has that role")
)

// RoleHandler serves RoleService, the contract in roles.proto.
type RoleHandler struct {
	store *PostgresStore
}

// NewRoleHandler returns a RoleHandler that keeps its roles in store.
func NewRoleHandler(store *PostgresStore) *RoleHandler {
	return &RoleHandler{store: store}
}

// ListRoles returns the built-in roles, and then the organization's own.
func (h *RoleHandler) ListRoles(
	ctx context.Context, req *identityv1.ListRolesRequest,
) (*identityv1.ListRolesResponse, error) {
	roles, err := h.store.ListRoles(ctx)
	if err != nil {
		return nil, coded(err)
	}
	res := &identityv1.ListRolesResponse{}
	for _, name := range authz.Roles {
		perms, _ := authz.BuiltIn(name)
		res.Roles = append(res.Roles, roleToProto(Role{Name: name, Permissions: perms}))
	}
	for _, role := range roles {
		res.Roles = append(res.Roles, roleToProto(role))
	}
	return res, nil
}

// CreateRole checks the name and the permissions, and stores a new role.
func (h *RoleHandler) CreateRole(
	ctx context.Context, req *identityv1.CreateRoleRequest,
) (*identityv1.CreateRoleResponse, error) {
	name := req.GetName()
	if len(name) < 2 || len(name) > 40 || !slugRE.MatchString(name) {
		return nil, invalid("name must be 2 to 40 lowercase letters, digits and single dashes")
	}
	if _, taken := authz.BuiltIn(name); taken {
		return nil, coded(ErrRoleExists)
	}
	perms, err := validPermissions(ctx, req.GetPermissions())
	if err != nil {
		return nil, err
	}
	role, err := h.store.CreateRole(ctx, name, perms)
	if err != nil {
		return nil, coded(err)
	}
	return &identityv1.CreateRoleResponse{Role: roleToProto(role)}, nil
}

// validPermissions checks a role's permissions against the list we know, and
// against the caller's own. It returns them sorted, each one once.
func validPermissions(ctx context.Context, perms []string) ([]string, error) {
	if len(perms) == 0 {
		return nil, invalid("a role needs at least one permission")
	}
	for _, p := range perms {
		if !authz.Known(p) {
			return nil, invalid("there's no permission called " + p)
		}
	}
	perms = slices.Compact(slices.Sorted(slices.Values(perms)))
	return perms, mayGive(ctx, perms)
}

// UpdateRole replaces a role's permissions.
func (h *RoleHandler) UpdateRole(
	ctx context.Context, req *identityv1.UpdateRoleRequest,
) (*identityv1.UpdateRoleResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	perms, err := validPermissions(ctx, req.GetPermissions())
	if err != nil {
		return nil, err
	}
	role, err := h.store.UpdateRole(ctx, id, perms)
	if err != nil {
		return nil, coded(err)
	}
	return &identityv1.UpdateRoleResponse{Role: roleToProto(role)}, nil
}

// DeleteRole removes a role that nobody has.
func (h *RoleHandler) DeleteRole(
	ctx context.Context, req *identityv1.DeleteRoleRequest,
) (*identityv1.DeleteRoleResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	if err := h.store.DeleteRole(ctx, id); err != nil {
		return nil, coded(err)
	}
	return &identityv1.DeleteRoleResponse{}, nil
}

func roleToProto(r Role) *identityv1.Role {
	role := &identityv1.Role{Name: r.Name, Permissions: r.Permissions, BuiltIn: r.ID == nil}
	if r.ID != nil {
		role.Id = r.ID.String()
	}
	return role
}
