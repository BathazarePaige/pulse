package identity

import (
	"context"
	"errors"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// An SSOConnection is how an organization's people log in through its own
// identity provider.
type SSOConnection struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	DefaultRole  Role // what somebody gets at their first login
	Enforced     bool // a password doesn't open this organization, except an owner's
}

// What single sign-on can say went wrong.
var (
	ErrNoSSO         = errors.New("this organization has no single sign-on")
	ErrSSORequired   = errors.New("this organization logs in through its identity provider")
	ErrAccountExists = errors.New("this address has a Pulse account already: ask for an invitation")
)

// SetSSO stores the connection of the tenant in ctx, in place of any it had.
// Requiring it logs everybody out who isn't an owner.
func (s *PostgresStore) SetSSO(ctx context.Context, c SSOConnection) error {
	return s.inTenantTx(ctx, func(tx pgx.Tx, q *db.Queries, org uuid.UUID) error {
		sealed, err := s.keys.Seal(ctx, clientSecretOf(org), c.ClientSecret)
		if err != nil {
			return err
		}
		name, roleID := c.DefaultRole.columns()
		err = q.SetSSOConnection(ctx, db.SetSSOConnectionParams{
			TenantID: org, Issuer: c.Issuer, ClientID: c.ClientID, ClientSecretSealed: sealed,
			DefaultRole: name, DefaultRoleID: roleID, Enforced: c.Enforced,
		})
		if err != nil {
			return err
		}
		if c.Enforced {
			if err := q.EndMemberSessions(ctx, org); err != nil {
				return err
			}
		}
		// The issuer and whether it's required. Never the client secret.
		sso := audit.Target{Kind: "sso_connection", ID: org.String(), Name: c.Issuer}
		return audit.Record(ctx, tx, events.IdentityAudit, "sso.configured", sso,
			audit.Changed("issuer", "", c.Issuer), audit.Changed("enforced", "", c.Enforced))
	})
}

// SSO returns the connection of the tenant in ctx, or ErrNoSSO.
func (s *PostgresStore) SSO(ctx context.Context) (SSOConnection, error) {
	var c SSOConnection
	err := s.inTenant(ctx, func(q *db.Queries, org uuid.UUID) error {
		row, err := q.GetSSOConnection(ctx, org)
		if err != nil {
			return err
		}
		secret, err := s.keys.Open(ctx, clientSecretOf(org), row.ClientSecretSealed)
		c = SSOConnection{
			Issuer: row.Issuer, ClientID: row.ClientID, ClientSecret: secret,
			Enforced: row.Enforced,
			DefaultRole: Role{
				ID: row.DefaultRoleID, Name: row.DefaultRole,
				Permissions: permissionsOf(row.DefaultRole, row.Permissions),
			},
		}
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return SSOConnection{}, ErrNoSSO
	}
	return c, err
}

// RemoveSSO deletes the connection of the tenant in ctx, or returns ErrNoSSO.
func (s *PostgresStore) RemoveSSO(ctx context.Context) error {
	var n int64
	err := s.inTenantTx(ctx, func(tx pgx.Tx, q *db.Queries, org uuid.UUID) (err error) {
		n, err = q.DeleteSSOConnection(ctx, org)
		if err != nil || n == 0 {
			return err
		}
		sso := audit.Target{Kind: "sso_connection", ID: org.String()}
		return audit.Record(ctx, tx, events.IdentityAudit, "sso.removed", sso)
	})
	if err == nil && n == 0 {
		return ErrNoSSO
	}
	return err
}

// SSOOf returns the organization with this slug, and its connection. An
// organization we don't have is ErrNoSSO too: a stranger can't tell them apart.
func (s *PostgresStore) SSOOf(ctx context.Context, slug string) (uuid.UUID, SSOConnection, error) {
	org, err := s.q.GetOrganizationBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil(), SSOConnection{}, ErrNoSSO
	}
	if err != nil {
		return uuid.Nil(), SSOConnection{}, err
	}
	// We pick the tenant ourselves again: the slug in the address names it, like at login.
	c, err := s.SSO(tenant.With(ctx, org.ID))
	return org.ID, c, err
}

// PasswordAllowed returns ErrSSORequired when the organization requires single
// sign-on, and the user isn't one of its owners. An owner keeps a password, so
// a provider that's down can't lock a whole organization out.
func (s *PostgresStore) PasswordAllowed(ctx context.Context, userID *uuid.UUID, orgID uuid.UUID) error {
	return s.inTenant(tenant.With(ctx, orgID), func(q *db.Queries, org uuid.UUID) error {
		c, err := q.GetSSOConnection(ctx, org)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !c.Enforced) {
			return nil
		}
		if err != nil {
			return err
		}
		if userID == nil {
			return ErrSSORequired
		}
		m, err := q.GetMembership(ctx, db.GetMembershipParams{TenantID: org, UserID: userID})
		if err == nil && m.Role != authz.Owner {
			err = ErrSSORequired
		}
		return err
	})
}

// SSOLogin returns the user that a subject at the organization's provider is.
// The first time we see a subject, it's tied to the member with that email, or
// to a new user. And whoever the provider lets in is a member: with the
// connection's default role, when they aren't one yet. All of it in one transaction.
func (s *PostgresStore) SSOLogin(
	ctx context.Context, orgID uuid.UUID, c SSOConnection, subject, email string,
) (User, error) {
	var user db.User
	err := s.inTenantTx(tenant.With(ctx, orgID), func(tx pgx.Tx, q *db.Queries, org uuid.UUID) error {
		who := db.GetSSOIdentityParams{TenantID: org, Issuer: c.Issuer, Subject: subject}
		userID, err := q.GetSSOIdentity(ctx, who)
		known := err == nil
		if errors.Is(err, pgx.ErrNoRows) {
			// A new subject. Somebody who's on the team already, with this address?
			var member *uuid.UUID
			member, err = q.GetMemberUser(ctx, db.GetMemberUserParams{TenantID: org, Email: email})
			if err == nil && member != nil {
				userID = *member
			}
		}
		switch {
		case err == nil:
			user, err = q.GetUser(ctx, userID)
		case errors.Is(err, pgx.ErrNoRows):
			user, err = q.CreateSSOUser(ctx, email)
		}
		if err != nil {
			return err
		}
		if !known {
			err := q.AddSSOIdentity(ctx, db.AddSSOIdentityParams{
				TenantID: org, Issuer: c.Issuer, Subject: subject, UserID: user.ID,
			})
			if err != nil {
				return err
			}
		}
		member, err := q.IsMember(ctx, db.IsMemberParams{TenantID: org, UserID: &user.ID})
		if err != nil || member {
			return err
		}
		name, roleID := c.DefaultRole.columns()
		id, err := q.AddMember(ctx, db.AddMemberParams{
			TenantID: org, UserID: &user.ID, Email: user.Email, Role: name, RoleID: roleID,
		})
		if err != nil {
			return err
		}
		return announce(ctx, tx, q, org, id, events.MemberJoined)
	})
	if pgCode(err) == uniqueViolation {
		return User{}, ErrAccountExists
	}
	return User(user), err
}
