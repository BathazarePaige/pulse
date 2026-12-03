package identity

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/pquerna/otp/totp"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

const (
	totpPeriod    = 30              // seconds one code is shown for
	pendingTTL    = 5 * time.Minute // how long a login waits for its code
	recoveryCodes = 10              // how many a user gets
)

// stepOf returns the thirty-second step that code is right for. It tries the
// step we're in, the one before and the one after, because the clock in
// somebody's phone is never exactly ours.
func stepOf(secret, code string, now time.Time) (step int64, ok bool) {
	current := now.Unix() / totpPeriod
	for _, step := range []int64{current, current - 1, current + 1} {
		want, err := totp.GenerateCode(secret, time.Unix(step*totpPeriod, 0))
		if err == nil && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// newRecoveryCodes returns ten codes for somebody to keep, and their hashes for us.
func newRecoveryCodes() (codes []string, hashes [][]byte) {
	for range recoveryCodes {
		text := rand.Text() // we use 16 of its characters: 80 random bits
		code := text[:4] + "-" + text[4:8] + "-" + text[8:12] + "-" + text[12:16]
		codes, hashes = append(codes, code), append(hashes, hashToken(code))
	}
	return codes, hashes
}

// caller returns the user a call is about, for the calls people make about
// their own account. The gateway put them in the token.
func caller(ctx context.Context) (uuid.UUID, error) {
	who, _ := authn.From(ctx)
	id, err := uuid.Parse(who.Subject)
	if err != nil {
		return id, connect.NewError(connect.CodeUnauthenticated, errors.New("log in first"))
	}
	return id, nil
}

// EnrollTOTP makes a secret for the caller's authenticator app.
func (h *AuthHandler) EnrollTOTP(
	ctx context.Context, req *identityv1.EnrollTOTPRequest,
) (*identityv1.EnrollTOTPResponse, error) {
	id, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	user, err := h.store.User(ctx, id)
	if err != nil {
		return nil, coded(err)
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Pulse", AccountName: user.Email})
	if err != nil {
		return nil, err
	}
	if err := h.store.StartTOTP(ctx, id, key.Secret()); err != nil {
		return nil, coded(err)
	}
	return &identityv1.EnrollTOTPResponse{Secret: key.Secret(), Uri: key.URL()}, nil
}

// ConfirmTOTP turns two-factor on, once the caller's app has shown that it
// knows the secret. It answers with the recovery codes, this one time.
func (h *AuthHandler) ConfirmTOTP(
	ctx context.Context, req *identityv1.ConfirmTOTPRequest,
) (*identityv1.ConfirmTOTPResponse, error) {
	id, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	secret, on, err := h.store.TOTP(ctx, id)
	switch {
	case err != nil:
		return nil, err
	case on:
		return nil, coded(ErrTwoFactorOn)
	case secret == "":
		return nil, coded(ErrNoSecret)
	}
	step, ok := stepOf(secret, strings.TrimSpace(req.GetCode()), h.now())
	if !ok {
		return nil, coded(ErrBadCode)
	}
	codes, hashes := newRecoveryCodes()
	if err := h.store.ConfirmTOTP(ctx, id, step, hashes); err != nil {
		return nil, coded(err)
	}
	return &identityv1.ConfirmTOTPResponse{RecoveryCodes: codes}, nil
}

// A pending login is a password that was right, waiting for a code.
type pending struct {
	UserID uuid.UUID `json:"user_id"`
	OrgID  uuid.UUID `json:"org_id"`
	How    evidence  `json:"how"` // what was shown so far
}

// pend puts a login away until its code arrives, and returns the token that finds it.
func (h *AuthHandler) pend(ctx context.Context, userID, orgID uuid.UUID, how evidence) (string, error) {
	token, _ := newToken()
	p := pending{UserID: userID, OrgID: orgID, How: how}
	return token, h.stash.Put(ctx, stashKey("login:pending", token), p, pendingTTL)
}

// FinishLogIn is the second half of a login: a pending token, and the code
// that turns it into a session.
func (h *AuthHandler) FinishLogIn(
	ctx context.Context, req *identityv1.FinishLogInRequest,
) (*identityv1.FinishLogInResponse, error) {
	key := stashKey("login:pending", req.GetPendingToken())
	var p pending
	if err := h.stash.Get(ctx, key, &p); err != nil {
		return nil, coded(err)
	}
	user, err := h.store.User(ctx, p.UserID)
	if err != nil {
		return nil, coded(err)
	}
	// The organization may have stopped taking passwords while this one waited.
	if err := h.store.PasswordAllowed(ctx, &user.ID, p.OrgID); err != nil {
		return nil, coded(err)
	}
	// A guess at a code counts like a guess at a password, on the same counters.
	if wait := h.limits.Attempt(ctx, user.Email, req.GetClientAddress()); wait > 0 {
		return nil, tooMany(wait)
	}
	if err := h.secondFactor(ctx, user.ID, req.GetCode()); err != nil {
		return nil, coded(err)
	}
	if err := h.stash.Drop(ctx, key); err != nil {
		return nil, err
	}
	h.limits.Forgive(ctx, user.Email)
	how := p.How
	how.Via, how.SecondFactor = cmp.Or(how.Via, viaPassword), true
	session, err := h.start(ctx, user, p.OrgID, how)
	if err != nil {
		return nil, err
	}
	return &identityv1.FinishLogInResponse{Session: session}, nil
}

// secondFactor checks what somebody typed as their second factor: six digits
// from the app, or one of their recovery codes.
func (h *AuthHandler) secondFactor(ctx context.Context, userID uuid.UUID, code string) error {
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) != 6 {
		return h.store.UseRecoveryCode(ctx, userID, hashToken(code))
	}
	secret, on, err := h.store.TOTP(ctx, userID)
	if err != nil {
		return err
	}
	step, ok := stepOf(secret, code, h.now())
	if !on || !ok {
		return ErrBadCode
	}
	// The code is right. It still has to be the first time we see it.
	return h.store.UseTOTPStep(ctx, userID, step)
}
