package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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
	"github.com/dev-marker/pulse/internal/identity/password"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/egress"
)

const (
	sessionTTL = 7 * 24 * time.Hour // how long a login lasts
	verifyTTL  = 24 * time.Hour     // how long the link in a verification email works
	resetTTL   = time.Hour          // how long a password reset link works
)

// A Limiter slows down password guessing.
type Limiter interface {
	// Attempt counts one login attempt against an email and an address. It returns
	// how long the caller has to wait, when there have been too many.
	Attempt(ctx context.Context, email, address string) time.Duration
	// Forgive forgets the attempts against an email, after a login that worked.
	Forgive(ctx context.Context, email string)
}

// AuthHandler serves AuthService, the contract in auth.proto.
type AuthHandler struct {
	store   *PostgresStore
	hasher  *password.Hasher
	limits  Limiter
	stash   *Stash
	mailer  Mailer
	log     *slog.Logger
	baseURL string           // where the links in our emails point: the gateway
	decoy   string           // a real hash of a password nobody has, for logins with no user
	idps    *providers       // the identity providers we've talked to
	now     func() time.Time // the clock that one-time codes are checked against
}

// NewAuthHandler returns an AuthHandler. Links in its emails start with baseURL,
// and guard says which identity providers it may reach.
func NewAuthHandler(
	store *PostgresStore, hasher *password.Hasher, limits Limiter, stash *Stash, mailer Mailer,
	log *slog.Logger, baseURL string, guard *egress.Guard,
) *AuthHandler {
	decoy, _ := hasher.Hash(context.Background(), rand.Text()) // can't fail without a deadline
	return &AuthHandler{
		store: store, hasher: hasher, limits: limits, stash: stash, mailer: mailer,
		log: log, baseURL: baseURL, decoy: decoy, idps: newProviders(guard), now: time.Now,
	}
}

// newToken returns a random token for somebody to hold, and its SHA-256 for us to store.
func newToken() (token string, hash []byte) {
	token = rand.Text() // 26 characters, 130 bits
	return token, hashToken(token)
}

// hashToken is what we keep of a token. A fast hash is right here: unlike a
// password, a random token can't be guessed, so there's nothing to slow down.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// SignUp creates a user and their organization, sends the verification email,
// and logs the new user in.
func (h *AuthHandler) SignUp(
	ctx context.Context, req *identityv1.SignUpRequest,
) (*identityv1.SignUpResponse, error) {
	addr, err := mail.ParseAddress(req.GetEmail())
	if err != nil || addr.Name != "" {
		return nil, invalid("email must be an address like ada@example.com")
	}
	email := strings.ToLower(addr.Address)
	if err := validPassword(req.GetPassword()); err != nil {
		return nil, err
	}
	name, slug, err := validOrganization(req.GetOrganizationName(), req.GetOrganizationSlug())
	if err != nil {
		return nil, err
	}
	hash, err := h.hasher.Hash(ctx, req.GetPassword())
	if err != nil {
		return nil, err
	}
	user, org, err := h.store.SignUp(ctx, email, hash, name, slug)
	if err != nil {
		return nil, coded(err)
	}
	h.sendVerification(ctx, user)
	session, err := h.start(ctx, user, org.ID, evidence{Via: viaPassword})
	if err != nil {
		return nil, err
	}
	session.State = string(SettingUp) // until its onboarding is done
	return &identityv1.SignUpResponse{Session: session}, nil
}

// validPassword is our one rule for a password: its length.
func validPassword(p string) error {
	if len(p) < 12 || len(p) > 128 {
		return invalid("password must be 12 to 128 characters")
	}
	return nil
}

// The two refusals a login can get. errBadLogin is the one answer to every login
// that fails, whatever the reason.
var (
	errBadLogin = connect.NewError(connect.CodeUnauthenticated,
		errors.New("wrong email, password or organization"))
	errTooMany = errors.New("too many attempts, try again later")
)

// tooMany is the refusal for one guess too many. It says how long to wait.
func tooMany(wait time.Duration) error {
	err := connect.NewError(connect.CodeResourceExhausted, errTooMany)
	err.Meta().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
	return err
}

// LogIn checks an email and a password, and starts a session in one organization.
// For somebody with a second factor, it answers with a pending token instead.
func (h *AuthHandler) LogIn(
	ctx context.Context, req *identityv1.LogInRequest,
) (*identityv1.LogInResponse, error) {
	email := strings.ToLower(strings.TrimSpace(req.GetEmail()))
	// Nothing longer than a real email or a real password gets counted or hashed.
	if len(email) > 254 || len(req.GetPassword()) > 128 {
		return nil, errBadLogin
	}
	if wait := h.limits.Attempt(ctx, email, req.GetClientAddress()); wait > 0 {
		return nil, tooMany(wait)
	}
	user, err := h.store.UserByEmail(ctx, email)
	known := err == nil
	if err != nil && !errors.Is(err, ErrNoUser) {
		return nil, err
	}
	// No such user? We still check a password, so a wrong email takes just as long.
	// And somebody who only logs in through their company has no hash to check.
	hash := h.decoy
	if known && user.PasswordHash != "" {
		hash = user.PasswordHash
	}
	ok, err := h.hasher.Verify(ctx, hash, req.GetPassword())
	if err != nil {
		return nil, err
	}
	if !known || !ok {
		return nil, errBadLogin
	}
	h.rehash(ctx, user, req.GetPassword())
	slug := req.GetOrganizationSlug()
	if slug == "" {
		// No organization named: the person's own list decides.
		mine, err := h.store.MyOrganizations(ctx, user.ID)
		switch {
		case err != nil:
			return nil, err
		case len(mine) == 0:
			return nil, errBadLogin // in no organization: as good as no account
		case len(mine) > 1:
			return h.choose(ctx, user, mine)
		}
		slug = mine[0].Slug
	}
	orgID, err := h.store.MemberOf(ctx, user.ID, slug)
	if errors.Is(err, ErrNotFound) {
		return nil, errBadLogin
	}
	if err != nil {
		return nil, err
	}
	session, pending, err := h.finish(ctx, user, orgID, evidence{Via: viaPassword})
	if err != nil {
		return nil, err
	}
	return &identityv1.LogInResponse{Session: session, PendingToken: pending}, nil
}

// Evidence is how somebody showed who they are, for the session it starts.
type evidence struct {
	Via          string `json:"via"`           // a password, or single sign-on
	SecondFactor bool   `json:"second_factor"` // and whether a second factor was checked
}

// finish is the end of every way into an organization: a login, a choice
// after one, and a switch. The organization's own rules come first. Then a
// person with a second factor that wasn't checked yet gets a pending token,
// and everybody else a session.
func (h *AuthHandler) finish(
	ctx context.Context, user User, orgID uuid.UUID, how evidence,
) (*identityv1.Session, string, error) {
	// Does this organization take passwords, from this person?
	if err := h.store.PasswordAllowed(ctx, &user.ID, orgID); err != nil {
		return nil, "", coded(err)
	}
	_, twoFactor, err := h.store.TOTP(ctx, user.ID)
	if err != nil {
		return nil, "", err
	}
	if twoFactor && !how.SecondFactor {
		// Half a login. The guesses stay counted until the code is right too.
		token, err := h.pend(ctx, user.ID, orgID, how)
		return nil, token, err
	}
	h.limits.Forgive(ctx, user.Email)
	session, err := h.start(ctx, user, orgID, how)
	return session, "", err
}

// rehash stores the password again when its hash was made with older parameters.
// A login is the only moment we can: it's the only time we hold the password.
func (h *AuthHandler) rehash(ctx context.Context, user User, plain string) {
	if !h.hasher.NeedsRehash(user.PasswordHash) {
		return
	}
	hash, err := h.hasher.Hash(ctx, plain)
	if err == nil {
		err = h.store.SetPasswordHash(ctx, user.ID, hash)
	}
	if err != nil {
		h.log.WarnContext(ctx, "rehash failed", "user", user.ID, "err", err)
	}
}

// start makes a session for user in an organization, and returns it with its token.
func (h *AuthHandler) start(
	ctx context.Context, user User, orgID uuid.UUID, how evidence,
) (*identityv1.Session, error) {
	token, hash := newToken()
	expires := time.Now().Add(sessionTTL)
	if err := h.store.CreateSession(ctx, hash, user, orgID, expires, how); err != nil {
		return nil, err
	}
	return &identityv1.Session{
		Token:          token,
		UserId:         user.ID.String(),
		Email:          user.Email,
		Verified:       user.VerifiedAt != nil,
		OrganizationId: orgID.String(),
		ExpiresAt:      timestamppb.New(expires),
	}, nil
}

// LogOut ends the session with this token. From then on the token is just a string.
func (h *AuthHandler) LogOut(
	ctx context.Context, req *identityv1.LogOutRequest,
) (*identityv1.LogOutResponse, error) {
	if err := h.store.DeleteSession(ctx, hashToken(req.GetToken())); err != nil {
		return nil, err
	}
	return &identityv1.LogOutResponse{}, nil
}

// LookupSession says whose session a token is, and which organization it works in.
func (h *AuthHandler) LookupSession(
	ctx context.Context, req *identityv1.LookupSessionRequest,
) (*identityv1.LookupSessionResponse, error) {
	s, err := h.store.Session(ctx, hashToken(req.GetToken()))
	if err != nil {
		return nil, coded(err)
	}
	return &identityv1.LookupSessionResponse{Session: &identityv1.Session{
		UserId:         s.UserID.String(),
		Email:          s.Email,
		Verified:       s.VerifiedAt != nil,
		OrganizationId: s.OrganizationID.String(),
		ExpiresAt:      timestamppb.New(s.ExpiresAt),
		Role:           s.Role,
		Permissions:    s.Permissions,
		Suspended:      s.State == Suspended,
		State:          string(s.State),
	}}, nil
}

// AcceptInvitation makes the caller a member of the organization that invited
// them. A caller with a session joins as the user they are. A caller without
// one gets a new account for the invited address, and is logged in.
func (h *AuthHandler) AcceptInvitation(
	ctx context.Context, req *identityv1.AcceptInvitationRequest,
) (*identityv1.AcceptInvitationResponse, error) {
	slug, link := req.GetOrganizationSlug(), hashToken(req.GetToken())
	who, _ := authn.From(ctx)
	if userID, err := uuid.Parse(who.Subject); err == nil {
		if _, _, err := h.store.AcceptInvitation(ctx, slug, link, &userID, ""); err != nil {
			return nil, coded(err)
		}
		return &identityv1.AcceptInvitationResponse{}, nil
	}
	if err := validPassword(req.GetPassword()); err != nil {
		return nil, err
	}
	hash, err := h.hasher.Hash(ctx, req.GetPassword())
	if err != nil {
		return nil, err
	}
	user, orgID, err := h.store.AcceptInvitation(ctx, slug, link, nil, hash)
	if errors.Is(err, ErrEmailTaken) {
		err = errors.New("this address has an account: log in, and accept from there")
		return nil, connect.NewError(connect.CodeAlreadyExists, err)
	}
	if err != nil {
		return nil, coded(err)
	}
	session, err := h.start(ctx, user, orgID, evidence{Via: viaPassword})
	if err != nil {
		return nil, err
	}
	return &identityv1.AcceptInvitationResponse{Session: session}, nil
}

// sendVerification emails user a link that proves the address is theirs. A failure
// is logged and doesn't undo the sign-up: the account exists either way.
func (h *AuthHandler) sendVerification(ctx context.Context, user User) {
	token, hash := newToken()
	expires := time.Now().Add(verifyTTL)
	err := h.store.CreateEmailToken(ctx, hash, user.ID, purposeVerify, expires)
	if err == nil {
		_, err = h.mailer.SendAccountEmail(ctx, &notifyv1.SendAccountEmailRequest{
			Kind: notifyv1.AccountEmail_ACCOUNT_EMAIL_VERIFY, To: user.Email,
			Link: h.baseURL + "/v1/verify-email?token=" + token, ExpiresAt: timestamppb.New(expires),
		})
	}
	if err != nil {
		h.log.ErrorContext(ctx, "verification email not sent", "user", user.ID, "err", err)
	}
}

// VerifyEmail uses up the link from a verification email.
func (h *AuthHandler) VerifyEmail(
	ctx context.Context, req *identityv1.VerifyEmailRequest,
) (*identityv1.VerifyEmailResponse, error) {
	if err := h.store.VerifyEmail(ctx, hashToken(req.GetToken())); err != nil {
		return nil, coded(err)
	}
	return &identityv1.VerifyEmailResponse{}, nil
}

// RequestPasswordReset emails a reset link, when the email has an account. The
// answer is the same either way, so nobody can use it to ask who has one.
func (h *AuthHandler) RequestPasswordReset(
	ctx context.Context, req *identityv1.RequestPasswordResetRequest,
) (*identityv1.RequestPasswordResetResponse, error) {
	email := strings.ToLower(strings.TrimSpace(req.GetEmail()))
	// The work starts after we've answered. So the answer takes the same time
	// for every email, and it doesn't wait for a mail server.
	go h.sendReset(context.WithoutCancel(ctx), email)
	return &identityv1.RequestPasswordResetResponse{}, nil
}

// sendReset emails a reset link to the user with this email, if there is one.
func (h *AuthHandler) sendReset(ctx context.Context, email string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	user, err := h.store.UserByEmail(ctx, email)
	if errors.Is(err, ErrNoUser) {
		return
	}
	token, hash := newToken()
	expires := time.Now().Add(resetTTL)
	if err == nil {
		err = h.store.CreateEmailToken(ctx, hash, user.ID, purposeReset, expires)
	}
	if err == nil {
		_, err = h.mailer.SendAccountEmail(ctx, &notifyv1.SendAccountEmailRequest{
			Kind: notifyv1.AccountEmail_ACCOUNT_EMAIL_RESET, To: user.Email,
			Link: h.baseURL + "/reset-password?token=" + token, ExpiresAt: timestamppb.New(expires),
		})
	}
	if err != nil {
		h.log.ErrorContext(ctx, "reset email not sent", "err", err)
	}
}

// ResetPassword sets a new password, for whoever holds the link from a reset email.
func (h *AuthHandler) ResetPassword(
	ctx context.Context, req *identityv1.ResetPasswordRequest,
) (*identityv1.ResetPasswordResponse, error) {
	if err := validPassword(req.GetNewPassword()); err != nil {
		return nil, err
	}
	hash, err := h.hasher.Hash(ctx, req.GetNewPassword())
	if err != nil {
		return nil, err
	}
	if err := h.store.ResetPassword(ctx, hashToken(req.GetToken()), hash); err != nil {
		return nil, coded(err)
	}
	return &identityv1.ResetPasswordResponse{}, nil
}
