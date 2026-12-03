package identity

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// inTenant runs fn in a transaction for the tenant in ctx, with our queries bound to it.
func (s *PostgresStore) inTenant(ctx context.Context, fn func(q *db.Queries, org uuid.UUID) error) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		return fn(s.q.WithTx(tx), org)
	})
}

// ListMembers returns the members of the tenant in ctx, oldest first.
func (s *PostgresStore) ListMembers(ctx context.Context) ([]Member, error) {
	var members []Member
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) error {
		rows, err := q.ListMembers(ctx, org)
		for _, row := range rows {
			m := Member(row)
			m.Permissions = permissionsOf(m.Role, m.Permissions)
			members = append(members, m)
		}
		return err
	})
	return members, err
}

// Member returns one member of the tenant in ctx, or ErrNoMember.
func (s *PostgresStore) Member(ctx context.Context, id uuid.UUID) (Member, error) {
	var m Member
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) error {
		row, err := q.GetMember(ctx, db.GetMemberParams{TenantID: org, ID: id})
		m = Member(row)
		m.Permissions = permissionsOf(m.Role, m.Permissions)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrNoMember
	}
	return m, err
}

// lastOwner reports whether the member with this ID is the tenant's only owner.
// It locks the owners' rows first. So two owners who demote each other in the
// same instant take turns, and the second one is refused.
func lastOwner(ctx context.Context, q *db.Queries, org, id uuid.UUID) (bool, error) {
	owners, err := q.LockOwners(ctx, org)
	return len(owners) == 1 && owners[0] == id, err
}

// ChangeRole gives a member another role, unless that would leave no owner.
func (s *PostgresStore) ChangeRole(ctx context.Context, id uuid.UUID, role Role) (Member, error) {
	var m Member
	err := s.inTenantTx(ctx, func(tx pgx.Tx, q *db.Queries, org uuid.UUID) error {
		last, err := lastOwner(ctx, q, org, id)
		if err != nil {
			return err
		}
		if last && role.Name != authz.Owner {
			return ErrLastOwner
		}
		was, err := q.GetMember(ctx, db.GetMemberParams{TenantID: org, ID: id})
		if err != nil {
			return err
		}
		name, roleID := role.columns()
		err = q.SetMemberRole(ctx, db.SetMemberRoleParams{TenantID: org, ID: id, Role: name, RoleID: roleID})
		if err != nil {
			return err
		}
		row, err := q.GetMember(ctx, db.GetMemberParams{TenantID: org, ID: id})
		m = Member(row)
		m.Permissions = role.Permissions
		if err != nil {
			return err
		}
		if err := announce(ctx, tx, q, org, id, events.MemberChanged); err != nil {
			return err
		}
		return audit.Record(ctx, tx, events.IdentityAudit, "member.role_changed", member(id, row.Email),
			audit.Changed("role", was.Role, row.Role))
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, ErrNoMember
	}
	return m, err
}

// RemoveMember deletes a member, and every session they have in this organization.
// Their account stays, and so do their seats in other organizations.
func (s *PostgresStore) RemoveMember(ctx context.Context, id uuid.UUID) error {
	err := s.inTenantTx(ctx, func(tx pgx.Tx, q *db.Queries, org uuid.UUID) error {
		last, err := lastOwner(ctx, q, org, id)
		if err != nil {
			return err
		}
		if last {
			return ErrLastOwner
		}
		was, err := q.GetMember(ctx, db.GetMemberParams{TenantID: org, ID: id})
		if err != nil {
			return err
		}
		// Announced while the row is still there to say who it was.
		if err := announce(ctx, tx, q, org, id, events.MemberLeft); err != nil {
			return err
		}
		userID, err := q.DeleteMember(ctx, db.DeleteMemberParams{TenantID: org, ID: id})
		if err != nil {
			return err
		}
		if userID != nil {
			err := q.DeleteSessionsIn(ctx, db.DeleteSessionsInParams{UserID: *userID, OrganizationID: org})
			if err != nil {
				return err
			}
		}
		return audit.Record(ctx, tx, events.IdentityAudit, "member.removed", member(id, was.Email),
			audit.Changed("role", was.Role, ""))
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoMember
	}
	return err
}

// member is a member of the team as the trail names them: by their address.
func member(id uuid.UUID, email string) audit.Target {
	return audit.Target{Kind: "member", ID: id.String(), Name: email}
}

// Role returns the role with this name: a built-in one, or one the tenant in
// ctx made. Any other name is ErrNoRole.
func (s *PostgresStore) Role(ctx context.Context, name string) (Role, error) {
	if perms, ok := authz.BuiltIn(name); ok {
		return Role{Name: name, Permissions: perms}, nil
	}
	var row db.Role
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) (err error) {
		row, err = q.GetRoleByName(ctx, db.GetRoleByNameParams{TenantID: org, Name: name})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, ErrNoRole
	}
	return roleOf(row), err
}

func roleOf(row db.Role) Role {
	return Role{ID: &row.ID, Name: row.Name, Permissions: row.Permissions}
}

// ListRoles returns the roles that the tenant in ctx made, by name.
func (s *PostgresStore) ListRoles(ctx context.Context) ([]Role, error) {
	var roles []Role
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) error {
		rows, err := q.ListRoles(ctx, org)
		for _, row := range rows {
			roles = append(roles, roleOf(row))
		}
		return err
	})
	return roles, err
}

// CreateRole stores a new role for the tenant in ctx, or returns ErrRoleExists.
func (s *PostgresStore) CreateRole(ctx context.Context, name string, perms []string) (Role, error) {
	var row db.Role
	err := s.inTenantTx(ctx, func(tx pgx.Tx, q *db.Queries, org uuid.UUID) (err error) {
		row, err = q.CreateRole(ctx, db.CreateRoleParams{TenantID: org, Name: name, Permissions: perms})
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, events.IdentityAudit, "role.created", role(row),
			audit.Changed("permissions", "", strings.Join(perms, " ")))
	})
	if pgCode(err) == uniqueViolation {
		return Role{}, ErrRoleExists
	}
	return roleOf(row), err
}

// UpdateRole replaces a role's permissions, or returns ErrNoRole.
func (s *PostgresStore) UpdateRole(ctx context.Context, id uuid.UUID, perms []string) (Role, error) {
	var row db.Role
	err := s.inTenantTx(ctx, func(tx pgx.Tx, q *db.Queries, org uuid.UUID) (err error) {
		row, err = q.UpdateRole(ctx, db.UpdateRoleParams{TenantID: org, ID: id, Permissions: perms})
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, events.IdentityAudit, "role.changed", role(row),
			audit.Changed("permissions", "", strings.Join(perms, " ")))
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, ErrNoRole
	}
	return roleOf(row), err
}

// DeleteRole removes a role. While a member or an invitation points at it, the
// foreign key refuses, and that becomes ErrRoleInUse.
func (s *PostgresStore) DeleteRole(ctx context.Context, id uuid.UUID) error {
	var n int64
	err := s.inTenantTx(ctx, func(tx pgx.Tx, q *db.Queries, org uuid.UUID) (err error) {
		n, err = q.DeleteRole(ctx, db.DeleteRoleParams{TenantID: org, ID: id})
		if err != nil || n == 0 {
			return err
		}
		gone := audit.Target{Kind: "role", ID: id.String()}
		return audit.Record(ctx, tx, events.IdentityAudit, "role.deleted", gone)
	})
	switch {
	case pgCode(err) == foreignKeyViolation:
		return ErrRoleInUse
	case err == nil && n == 0:
		return ErrNoRole
	}
	return err
}

// role is a custom role as the trail names it.
func role(r db.Role) audit.Target {
	return audit.Target{Kind: "role", ID: r.ID.String(), Name: r.Name}
}

// Invite stores an invitation for the tenant in ctx, and returns it with the
// organization it's for. An address that's already a member is ErrMemberExists.
func (s *PostgresStore) Invite(
	ctx context.Context, email string, role Role, tokenHash []byte, by uuid.UUID, expires time.Time,
) (Invitation, Organization, error) {
	inv := Invitation{Email: email, Role: role.Name, ExpiresAt: expires}
	var org db.Organization
	err := s.inTenantTx(ctx, func(tx pgx.Tx, q *db.Queries, id uuid.UUID) (err error) {
		if org, err = q.GetOrganization(ctx, id); err != nil {
			return err
		}
		inviter, err := q.GetUser(ctx, by)
		if err != nil {
			return err
		}
		inv.InvitedBy = inviter.Email
		member, err := q.IsMemberEmail(ctx, db.IsMemberEmailParams{TenantID: id, Email: email})
		if err != nil {
			return err
		}
		if member {
			return ErrMemberExists
		}
		name, roleID := role.columns()
		inv.ID, err = q.Invite(ctx, db.InviteParams{
			TenantID: id, Email: email, Role: name, RoleID: roleID,
			TokenHash: tokenHash, InvitedBy: by, ExpiresAt: expires,
		})
		if err != nil {
			return err
		}
		invited := audit.Target{Kind: "invitation", ID: inv.ID.String(), Name: email}
		return audit.Record(ctx, tx, events.IdentityAudit, "member.invited", invited,
			audit.Changed("role", "", role.Name))
	})
	return inv, organization(org), err
}

// ListInvitations returns the tenant's invitations that are still waiting.
func (s *PostgresStore) ListInvitations(ctx context.Context) ([]Invitation, error) {
	var invitations []Invitation
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) error {
		rows, err := q.ListInvitations(ctx, org)
		for _, row := range rows {
			invitations = append(invitations, Invitation(row))
		}
		return err
	})
	return invitations, err
}

// RevokeInvitation deletes an invitation, or returns ErrNoInvitation.
func (s *PostgresStore) RevokeInvitation(ctx context.Context, id uuid.UUID) error {
	var n int64
	err := s.inTenantTx(ctx, func(tx pgx.Tx, q *db.Queries, org uuid.UUID) (err error) {
		n, err = q.RevokeInvitation(ctx, db.RevokeInvitationParams{TenantID: org, ID: id})
		if err != nil || n == 0 {
			return err
		}
		gone := audit.Target{Kind: "invitation", ID: id.String()}
		return audit.Record(ctx, tx, events.IdentityAudit, "invitation.revoked", gone)
	})
	if err == nil && n == 0 {
		return ErrNoInvitation
	}
	return err
}
