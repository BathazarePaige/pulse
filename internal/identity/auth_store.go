package identity

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/telemetry"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A User is a person who can log in. It belongs to no tenant.
type User struct {
	ID           uuid.UUID
	Email        string
	PasswordHash string
	VerifiedAt   *time.Time
	CreatedAt    time.Time
}

// A Session is one login: a user, working in one organization, until it expires.
// The role and its permissions are read again at every lookup, never stored.
type Session struct {
	UserID         uuid.UUID
	OrganizationID uuid.UUID
	ExpiresAt      time.Time
	Email          string
	VerifiedAt     *time.Time
	Role           string
	Permissions    []string
	State          State  // where its organization is in its life
	Via            string // how it was started: through a password, or single sign-on
	SecondFactor   bool   // whether a second factor was checked when it was
}

// How a session was started. A switch to another organization carries it on.
const (
	viaPassword = "password"
	viaSSO      = "sso"
)

// What sign-up and login can say went wrong.
var (
	ErrEmailTaken = errors.New("email is already registered")
	ErrNoUser     = errors.New("no such user")
	ErrNoSession  = errors.New("no such session")
	ErrBadLink    = errors.New("this link is used, expired, or was never ours")
	ErrNotInvited = errors.New("this invitation is for another address")
)

// SignUp stores a user, an organization, and the membership that makes the user
// its owner. All three commit, or none of them does.
func (s *PostgresStore) SignUp(
	ctx context.Context, email, hash, name, slug string,
) (User, Organization, error) {
	org := Organization{ID: uuid.NewV7(), Name: name, Slug: slug, CreatedAt: time.Now().UTC()}
	var user db.User
	// members is behind the row policy, so we work as the tenant we're creating.
	err := tenant.InTx(tenant.With(ctx, org.ID), s.db, func(tx pgx.Tx) (err error) {
		q := s.q.WithTx(tx)
		user, err = q.CreateUser(ctx, db.CreateUserParams{Email: email, PasswordHash: hash})
		if err != nil {
			return err
		}
		if err = q.CreateOrganization(ctx, db.CreateOrganizationParams(org)); err != nil {
			return err
		}
		owner := authz.Owner
		member, err := q.AddMember(ctx, db.AddMemberParams{
			TenantID: org.ID, UserID: &user.ID, Email: email, Role: &owner,
		})
		if err != nil {
			return err
		}
		if err := announce(ctx, tx, q, org.ID, member, events.MemberJoined); err != nil {
			return err
		}
		// The event commits with the rows it's about, or not at all.
		err = events.Add(ctx, tx, events.OrganizationCreated, &identityv1.OrganizationCreated{
			OrganizationId: org.ID.String(), Name: name, Slug: slug,
			OwnerUserId: user.ID.String(), OwnerEmail: email,
		})
		if err != nil {
			return err
		}
		// The first entry of the organization's trail: who made it.
		target := audit.Target{Kind: "organization", ID: org.ID.String(), Name: name}
		ctx := audit.AsPerson(ctx, user.ID, email)
		if err := audit.Record(ctx, tx, events.IdentityAudit, "organization.created", target); err != nil {
			return err
		}
		// And so does the decision to set it up: the starter takes it from here.
		return q.AddWorkflowStart(ctx, db.AddWorkflowStartParams{
			OrganizationID: org.ID, Workflow: onboarding, Reason: "signed up", Trace: telemetry.Traceparent(ctx),
		})
	})
	if pgErr := new(pgconn.PgError); errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		if pgErr.ConstraintName == "users_email_key" {
			return User{}, org, ErrEmailTaken
		}
		return User{}, org, ErrSlugTaken
	}
	return User(user), org, err
}

// UserByEmail returns the user with this email, or ErrNoUser.
func (s *PostgresStore) UserByEmail(ctx context.Context, email string) (User, error) {
	row, err := s.q.GetUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNoUser
	}
	return User(row), err
}

// MemberOf returns the ID of the organization with this slug, when the user is one
// of its members. Any other case is ErrNotFound: a caller can't tell them apart.
func (s *PostgresStore) MemberOf(ctx context.Context, userID uuid.UUID, slug string) (uuid.UUID, error) {
	org, err := s.q.GetOrganizationBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil(), ErrNotFound
	}
	if err != nil {
		return uuid.Nil(), err
	}
	// The second place we pick the tenant ourselves: to ask it one question about this user.
	var member bool
	err = tenant.InTx(tenant.With(ctx, org.ID), s.db, func(tx pgx.Tx) (err error) {
		member, err = s.q.WithTx(tx).IsMember(ctx, db.IsMemberParams{TenantID: org.ID, UserID: &userID})
		return err
	})
	if err == nil && !member {
		err = ErrNotFound
	}
	return org.ID, err
}

// SetPasswordHash replaces a user's password hash.
func (s *PostgresStore) SetPasswordHash(ctx context.Context, userID uuid.UUID, hash string) error {
	return s.q.SetPasswordHash(ctx, db.SetPasswordHashParams{ID: userID, PasswordHash: hash})
}

// CreateSession stores a session under the hash of its token, with how it was
// started. Signing in is in the organization's trail, with the person as the actor.
func (s *PostgresStore) CreateSession(
	ctx context.Context, tokenHash []byte, user User, orgID uuid.UUID, expires time.Time, how evidence,
) error {
	return tenant.InTx(tenant.With(ctx, orgID), s.db, func(tx pgx.Tx) error {
		err := s.q.WithTx(tx).CreateSession(ctx, db.CreateSessionParams{
			TokenHash: tokenHash, UserID: user.ID, OrganizationID: orgID, ExpiresAt: expires,
			Via: how.Via, SecondFactor: how.SecondFactor,
		})
		if err != nil {
			return err
		}
		ctx := audit.AsPerson(ctx, user.ID, user.Email)
		person := audit.Target{Kind: "person", ID: user.ID.String(), Name: user.Email}
		return audit.Record(ctx, tx, events.IdentityAudit, "person.signed_in", person,
			audit.Changed("via", "", how.Via))
	})
}

// Session returns the session with this token hash, and the role its user has
// today. It's ErrNoSession when there's no such session, when it has expired,
// and when the user isn't a member of its organization any more.
func (s *PostgresStore) Session(ctx context.Context, tokenHash []byte) (Session, error) {
	row, err := s.q.GetSession(ctx, tokenHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, err
	}
	session := Session{
		UserID: row.UserID, OrganizationID: row.OrganizationID, ExpiresAt: row.ExpiresAt,
		Email: row.Email, VerifiedAt: row.VerifiedAt, State: State(row.State),
		Via: row.Via, SecondFactor: row.SecondFactor,
	}
	// The third place we pick the tenant ourselves. The session's own row names it.
	member := db.GetMembershipParams{TenantID: row.OrganizationID, UserID: &row.UserID}
	err = tenant.InTx(tenant.With(ctx, row.OrganizationID), s.db, func(tx pgx.Tx) error {
		m, err := s.q.WithTx(tx).GetMembership(ctx, member)
		session.Role, session.Permissions = m.Role, permissionsOf(m.Role, m.Permissions)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	return session, err
}

// AcceptInvitation uses up an invitation, and makes its address a member of the
// organization that sent it. With no userID the address gets a new account,
// with this password hash. The invitation goes, and the user and the membership
// arrive, in one transaction. All of it, or none of it.
func (s *PostgresStore) AcceptInvitation(
	ctx context.Context, slug string, tokenHash []byte, userID *uuid.UUID, hash string,
) (User, uuid.UUID, error) {
	org, err := s.q.GetOrganizationBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, uuid.Nil(), ErrBadLink
	}
	if err != nil {
		return User{}, uuid.Nil(), err
	}
	var user db.User
	// The link names the organization, so we work as that tenant. Only the
	// token decides whether there's anything in it for this caller.
	err = s.inTenantTx(tenant.With(ctx, org.ID), func(tx pgx.Tx, q *db.Queries, _ uuid.UUID) error {
		inv, err := q.UseInvitation(ctx, db.UseInvitationParams{TenantID: org.ID, TokenHash: tokenHash})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBadLink
		}
		if err != nil {
			return err
		}
		if userID == nil {
			// A new account comes with a password. An organization that requires
			// single sign-on doesn't take those.
			if c, err := q.GetSSOConnection(ctx, org.ID); err == nil && c.Enforced {
				return ErrSSORequired
			}
			// They clicked a link we sent to this address. So it's theirs.
			user, err = q.CreateVerifiedUser(ctx, db.CreateVerifiedUserParams{
				Email: inv.Email, PasswordHash: hash,
			})
		} else {
			user, err = q.GetUser(ctx, *userID)
		}
		if err != nil {
			return err
		}
		if !strings.EqualFold(user.Email, inv.Email) {
			return ErrNotInvited
		}
		id, err := q.AddMember(ctx, db.AddMemberParams{
			TenantID: org.ID, UserID: &user.ID, Email: inv.Email, Role: inv.Role, RoleID: inv.RoleID,
		})
		if err != nil {
			return err
		}
		if err := announce(ctx, tx, q, org.ID, id, events.MemberJoined); err != nil {
			return err
		}
		// The token says who they are: they're the one who joined.
		ctx := audit.AsPerson(ctx, user.ID, user.Email)
		return audit.Record(ctx, tx, events.IdentityAudit, "member.joined", member(id, user.Email))
	})
	if pgErr := new(pgconn.PgError); errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		if pgErr.ConstraintName == "users_email_key" {
			return User{}, org.ID, ErrEmailTaken
		}
		return User{}, org.ID, ErrMemberExists
	}
	return User(user), org.ID, err
}

// DeleteSession ends a session. Ending one that's already gone is fine.
func (s *PostgresStore) DeleteSession(ctx context.Context, tokenHash []byte) error {
	return s.q.DeleteSession(ctx, tokenHash)
}

// The two kinds of link we email.
const (
	purposeVerify = "verify"
	purposeReset  = "reset"
)

// CreateEmailToken stores the hash of a link we're about to email to a user.
func (s *PostgresStore) CreateEmailToken(
	ctx context.Context, tokenHash []byte, userID uuid.UUID, purpose string, expires time.Time,
) error {
	return s.q.CreateEmailToken(ctx, db.CreateEmailTokenParams{
		TokenHash: tokenHash, UserID: userID, Purpose: purpose, ExpiresAt: expires,
	})
}

// VerifyEmail uses up a verification link, and marks its user's address as confirmed.
func (s *PostgresStore) VerifyEmail(ctx context.Context, tokenHash []byte) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		link := db.UseEmailTokenParams{TokenHash: tokenHash, Purpose: purposeVerify}
		userID, err := q.UseEmailToken(ctx, link)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBadLink
		}
		if err != nil {
			return err
		}
		return q.MarkVerified(ctx, userID)
	})
}

// ResetPassword uses up a reset link, stores the new password hash, and ends every
// session the user has. Whoever was logged in with the old password is out.
func (s *PostgresStore) ResetPassword(ctx context.Context, tokenHash []byte, hash string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		link := db.UseEmailTokenParams{TokenHash: tokenHash, Purpose: purposeReset}
		userID, err := q.UseEmailToken(ctx, link)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBadLink
		}
		if err != nil {
			return err
		}
		err = q.SetPasswordHash(ctx, db.SetPasswordHashParams{ID: userID, PasswordHash: hash})
		if err != nil {
			return err
		}
		if err = q.DeleteUserSessions(ctx, userID); err != nil {
			return err
		}
		// The link came out of their inbox, so the address is theirs.
		return q.MarkVerified(ctx, userID)
	})
}
