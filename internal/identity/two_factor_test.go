package identity

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/pquerna/otp/totp"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

// codeAt is what an authenticator app shows for a secret at a moment in time.
func codeAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, at)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// A code is right for its own thirty seconds, and for one step either side.
func TestStepOf(t *testing.T) {
	const secret = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	now := time.Unix(1_800_000_015, 0) // the middle of a step
	tests := []struct {
		name string
		made time.Duration // when the code was made, from now
		ok   bool
	}{
		{"the step we're in", 0, true},
		{"the step before: a slow typist", -30 * time.Second, true},
		{"the step after: a phone that runs fast", 30 * time.Second, true},
		{"an old code", -60 * time.Second, false},
		{"a code from the future", 60 * time.Second, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			made := now.Add(tt.made)
			step, ok := stepOf(secret, codeAt(t, secret, made), now)
			if ok != tt.ok || (ok && step != made.Unix()/30) {
				t.Fatalf("got step %d, %v", step, ok)
			}
		})
	}
	if _, ok := stepOf(secret, "12345", now); ok {
		t.Fatal("five digits passed for a code")
	}
	if _, ok := stepOf("not base32!", codeAt(t, secret, now), now); ok {
		t.Fatal("a secret that isn't one passed")
	}
}

// me is the context of a call that somebody makes about their own account.
func me(t *testing.T, session *identityv1.Session) context.Context {
	return authn.With(t.Context(), authn.Claims{Subject: session.GetUserId()})
}

// The whole life of a second factor: two steps to turn it on, two steps to log
// in, and every way a code is refused.
func TestTwoFactor(t *testing.T) {
	h, _ := newAuth(t)
	ada, session := signUp(t, h, "ada")
	now := time.Now()
	h.now = func() time.Time { return now }
	login := func() *identityv1.LogInResponse {
		t.Helper()
		res, err := h.LogIn(t.Context(), &identityv1.LogInRequest{
			Email: ada.GetEmail(), Password: ada.GetPassword(), OrganizationSlug: ada.GetOrganizationSlug(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	finish := func(pending, code string) (*identityv1.Session, error) {
		req := &identityv1.FinishLogInRequest{PendingToken: pending, Code: code}
		res, err := h.FinishLogIn(t.Context(), req)
		return res.GetSession(), err
	}
	confirm := func(code string) ([]string, error) {
		res, err := h.ConfirmTOTP(me(t, session), &identityv1.ConfirmTOTPRequest{Code: code})
		return res.GetRecoveryCodes(), err
	}

	// A code before there's a secret.
	_, err := confirm("123456")
	refused(t, "confirming with no secret", err, connect.CodeFailedPrecondition)

	// Step one: a secret, and the address that a QR code is made of.
	enrolled, err := h.EnrollTOTP(me(t, session), &identityv1.EnrollTOTPRequest{})
	if err != nil {
		t.Fatal(err)
	}
	secret := enrolled.GetSecret()
	if !strings.HasPrefix(enrolled.GetUri(), "otpauth://totp/Pulse:") ||
		!strings.Contains(enrolled.GetUri(), "secret="+secret) {
		t.Fatalf("the address is %s", enrolled.GetUri())
	}
	// Until a code has confirmed it, the secret doesn't count: a login is a login.
	if res := login(); res.GetSession() == nil || res.GetPendingToken() != "" {
		t.Fatalf("got %v, want a session", res)
	}
	_, err = confirm("000000")
	refused(t, "confirming with a wrong code", err, connect.CodeUnauthenticated)

	// Step two: the first code from the app. The recovery codes come back, once.
	recovery, err := confirm(codeAt(t, secret, now))
	if err != nil || len(recovery) != recoveryCodes {
		t.Fatalf("got %d recovery codes, %v", len(recovery), err)
	}
	_, err = h.EnrollTOTP(me(t, session), &identityv1.EnrollTOTPRequest{})
	refused(t, "a second secret", err, connect.CodeAlreadyExists)

	// From here on, the password is half a login.
	first := login()
	if first.GetSession() != nil || first.GetPendingToken() == "" {
		t.Fatalf("got %v, want a pending token and no session", first)
	}
	_, err = finish(first.GetPendingToken(), "000000")
	refused(t, "a wrong code", err, connect.CodeUnauthenticated)
	// The code that confirmed is still on the phone's screen. It has been used.
	_, err = finish(first.GetPendingToken(), codeAt(t, secret, now))
	refused(t, "a code a second time", err, connect.CodeUnauthenticated)

	// Thirty seconds later the app shows the next one.
	now = now.Add(30 * time.Second)
	in, err := finish(first.GetPendingToken(), codeAt(t, secret, now))
	if err != nil || in.GetToken() == "" || in.GetUserId() != session.GetUserId() {
		t.Fatalf("got %v, %v, want Ada's session", in, err)
	}
	// The pending token went with it.
	now = now.Add(30 * time.Second)
	_, err = finish(first.GetPendingToken(), codeAt(t, secret, now))
	refused(t, "a pending token a second time", err, connect.CodeUnauthenticated)
	_, err = finish("a-token-we-never-made", codeAt(t, secret, now))
	refused(t, "a made-up pending token", err, connect.CodeUnauthenticated)

	// A code from a step we've already passed, even one nobody typed.
	second := login().GetPendingToken()
	_, err = finish(second, codeAt(t, secret, now.Add(-30*time.Second)))
	refused(t, "an older code", err, connect.CodeUnauthenticated)

	// The phone is gone. A recovery code works, in small letters too, and once.
	if _, err := finish(second, strings.ToLower(recovery[0])); err != nil {
		t.Fatalf("a recovery code: %v", err)
	}
	third := login().GetPendingToken()
	_, err = finish(third, recovery[0])
	refused(t, "a recovery code a second time", err, connect.CodeUnauthenticated)
	if _, err := finish(third, recovery[1]); err != nil {
		t.Fatalf("the next recovery code: %v", err)
	}
	// What we keep of them is a hash.
	var stored int
	const count = "SELECT count(*) FROM recovery_codes WHERE code_hash = $1"
	_ = h.store.db.QueryRow(t.Context(), count, []byte(recovery[2])).Scan(&stored)
	if stored != 0 {
		t.Fatal("a recovery code itself is in the database")
	}
}

// counter is a Limiter that counts, and says wait when it's told to.
type counter struct {
	attempts, forgiven int
	wait               time.Duration
}

func (c *counter) Attempt(context.Context, string, string) time.Duration {
	c.attempts++
	return c.wait
}
func (c *counter) Forgive(context.Context, string) { c.forgiven++ }

// A guess at a code is counted where a guess at a password is. And the right
// password alone doesn't wipe the count.
func TestCodeGuessesAreCounted(t *testing.T) {
	h, _ := newAuth(t)
	limits := &counter{}
	h.limits = limits
	ada, session := signUp(t, h, "ada")
	enrolled, err := h.EnrollTOTP(me(t, session), &identityv1.EnrollTOTPRequest{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h.now = func() time.Time { return now }
	code := codeAt(t, enrolled.GetSecret(), now)
	if _, err := h.ConfirmTOTP(me(t, session), &identityv1.ConfirmTOTPRequest{Code: code}); err != nil {
		t.Fatal(err)
	}

	res, err := h.LogIn(t.Context(), &identityv1.LogInRequest{
		Email: ada.GetEmail(), Password: ada.GetPassword(), OrganizationSlug: ada.GetOrganizationSlug(),
	})
	if err != nil || limits.attempts != 1 || limits.forgiven != 0 {
		t.Fatalf("after the password: %d attempts, %d forgiven, %v", limits.attempts, limits.forgiven, err)
	}
	guess := &identityv1.FinishLogInRequest{PendingToken: res.GetPendingToken(), Code: "000000"}
	_, err = h.FinishLogIn(t.Context(), guess)
	if connect.CodeOf(err) != connect.CodeUnauthenticated || limits.attempts != 2 || limits.forgiven != 0 {
		t.Fatalf("after a wrong code: %d attempts, %d forgiven, %v", limits.attempts, limits.forgiven, err)
	}
	// One guess too many: even the right code has to wait.
	limits.wait = time.Minute
	now = now.Add(30 * time.Second)
	right := &identityv1.FinishLogInRequest{
		PendingToken: res.GetPendingToken(), Code: codeAt(t, enrolled.GetSecret(), now),
	}
	_, err = h.FinishLogIn(t.Context(), right)
	refused(t, "a code, after too many", err, connect.CodeResourceExhausted)
	limits.wait = 0
	if _, err := h.FinishLogIn(t.Context(), right); err != nil || limits.forgiven != 1 {
		t.Fatalf("the right code: %v, and %d forgiven", err, limits.forgiven)
	}
}
