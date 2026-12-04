package identity

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
	"github.com/dev-marker/pulse/internal/identity/migrations"
	"github.com/dev-marker/pulse/internal/identity/password"
	"github.com/dev-marker/pulse/internal/platform/crypt/crypttest"
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/redis/redistest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/jackc/pgx/v5"
)

// Tests hash with tiny parameters. The handler under test doesn't know the difference.
var cheap = password.Params{Memory: 64, Time: 1, Threads: 1}

// noLimit is a Limiter that never says wait.
type noLimit struct{}

func (noLimit) Attempt(context.Context, string, string) time.Duration { return 0 }
func (noLimit) Forgive(context.Context, string)                       {}

// outbox is a Mailer that keeps the links it's asked to send.
type outbox struct {
	mu   sync.Mutex
	sent []string
}

func (o *outbox) SendAccountEmail(
	_ context.Context, req *notifyv1.SendAccountEmailRequest,
) (*notifyv1.SendAccountEmailResponse, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sent = append(o.sent, req.GetLink())
	return &notifyv1.SendAccountEmailResponse{}, nil
}

// messages returns what was sent. It waits up to a second for the nth message,
// because a reset email leaves after its request has been answered.
func (o *outbox) messages(n int) []string {
	for range 100 {
		o.mu.Lock()
		sent := slices.Clone(o.sent)
		o.mu.Unlock()
		if len(sent) >= n {
			return sent
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

// newAuth returns an AuthHandler on the real database and the real Redis, and
// the mail it sends.
func newAuth(t *testing.T) (*AuthHandler, *outbox) {
	t.Helper()
	store := NewPostgresStore(pgtest.Open(t, "identity", migrations.FS), crypttest.Keys(t, "identity"))
	stash := NewStash(redistest.Open(t))
	mail := &outbox{}
	log := slog.New(slog.DiscardHandler)
	h := NewAuthHandler(store, password.New(cheap, 2), noLimit{}, stash, mail, log, "http://pulse.test",
		egress.New())
	return h, mail
}

// signUp creates a user and an organization that no other test has, and returns
// the request that made them, with the session it got back.
func signUp(t *testing.T, h *AuthHandler, name string) (*identityv1.SignUpRequest, *identityv1.Session) {
	t.Helper()
	id := uuid.NewV7().String()
	req := &identityv1.SignUpRequest{
		Email: name + "-" + id + "@acme.test", Password: "correct-horse-battery",
		OrganizationName: "Acme Inc", OrganizationSlug: "t-" + id,
	}
	res, err := h.SignUp(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	org, _ := uuid.Parse(res.GetSession().GetOrganizationId())
	t.Cleanup(func() {
		// The organization goes as its own tenant: the trigger that keeps
		// memberships in step needs to know whose they are.
		ctx := tenant.With(context.Background(), org)
		err := tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
			// The sign-up's event never reaches a relay: tests don't send welcome emails.
			const sent = "UPDATE outbox SET published_at = now() WHERE tenant_id = $1"
			if _, err := tx.Exec(ctx, sent, org); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "DELETE FROM organizations WHERE id = $1", org)
			return err
		})
		if err != nil {
			t.Errorf("cleaning up %s: %v", req.GetOrganizationSlug(), err)
		}
		// Then the person, unless a test made them a member somewhere else too.
		_, _ = h.store.db.Exec(ctx, "DELETE FROM users WHERE id = $1", res.GetSession().GetUserId())
	})
	// No workflow runs in these tests: the organization is set up the moment it exists.
	if err := h.store.Move(asPulse(t), org, Active, "set up", time.Now()); err != nil {
		t.Fatal(err)
	}
	const started = "DELETE FROM workflow_starts WHERE organization_id = $1"
	if _, err := h.store.db.Exec(t.Context(), started, org); err != nil {
		t.Fatal(err)
	}
	return req, res.GetSession()
}

// Sign-up makes three rows, and the third is behind the row policy.
func TestSignUp(t *testing.T) {
	h, _ := newAuth(t)
	req, session := signUp(t, h, "ada")
	org, _ := uuid.Parse(session.GetOrganizationId())

	members, err := h.store.ListMembers(tenant.With(t.Context(), org))
	if err != nil || len(members) != 1 {
		t.Fatalf("got %v, %v, want one member", members, err)
	}
	owner, user := members[0], session.GetUserId()
	if owner.Role != "owner" || owner.Email != req.GetEmail() || owner.UserID.String() != user {
		t.Fatalf("the organization's only member should be its owner, got %+v", owner)
	}
	stored, err := h.store.UserByEmail(t.Context(), req.GetEmail())
	if err != nil || stored.PasswordHash == req.GetPassword() || stored.VerifiedAt != nil {
		t.Fatalf("got %+v, %v, want an unverified user with a hashed password", stored, err)
	}
}

// A sign-up that fails half-way leaves nothing behind.
func TestSignUpIsAllOrNothing(t *testing.T) {
	h, mail := newAuth(t)
	first, _ := signUp(t, h, "ada")

	// Eve is new, and the slug she asks for is Ada's. Her user row is written
	// first, and then the organization is refused.
	eve := &identityv1.SignUpRequest{
		Email: "eve-" + uuid.NewV7().String() + "@initech.test", Password: "correct-horse-battery",
		OrganizationName: "Initech", OrganizationSlug: first.GetOrganizationSlug(),
	}
	_, err := h.SignUp(t.Context(), eve)
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("got %v, want already_exists", err)
	}
	if _, err := h.store.UserByEmail(t.Context(), eve.GetEmail()); !errors.Is(err, ErrNoUser) {
		t.Fatalf("the sign-up failed, and it left a user behind (err: %v)", err)
	}
	if sent := mail.messages(1); len(sent) != 1 {
		t.Fatalf("%d emails went out, want one: Ada's", len(sent))
	}

	// The same email again, in capitals, with a slug nobody has.
	again := &identityv1.SignUpRequest{
		Email: "ADA" + first.GetEmail()[3:], Password: "correct-horse-battery",
		OrganizationName: "Acme Two", OrganizationSlug: "t-" + uuid.NewV7().String(),
	}
	if _, err := h.SignUp(t.Context(), again); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("got %v, want already_exists", err)
	}
	if _, err := h.store.q.GetOrganizationBySlug(t.Context(), again.GetOrganizationSlug()); err == nil {
		t.Fatal("the sign-up failed, and it left an organization behind")
	}
}

// Every login that fails gets the same answer, so nobody learns which part was wrong.
func TestLogIn(t *testing.T) {
	h, _ := newAuth(t)
	ada, _ := signUp(t, h, "ada")
	hank, _ := signUp(t, h, "hank")

	slug, theirs := ada.GetOrganizationSlug(), hank.GetOrganizationSlug()
	capitals := "ADA" + ada.GetEmail()[3:]
	tests := []struct {
		name, email, password, org string
		ok                         bool
	}{
		{"the right password", ada.GetEmail(), ada.GetPassword(), slug, true},
		{"the email in capitals", capitals, ada.GetPassword(), slug, true},
		{"the wrong password", ada.GetEmail(), "correct-horse-batterx", slug, false},
		{"an email nobody has", "nobody@acme.test", ada.GetPassword(), slug, false},
		{"somebody else's organization", ada.GetEmail(), ada.GetPassword(), theirs, false},
		{"an organization nobody has", ada.GetEmail(), ada.GetPassword(), "no-such-org", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := h.LogIn(t.Context(), &identityv1.LogInRequest{
				Email: tt.email, Password: tt.password, OrganizationSlug: tt.org,
			})
			if tt.ok {
				if err != nil || res.GetSession().GetToken() == "" {
					t.Fatalf("got %v, %v, want a session", res, err)
				}
				return
			}
			if err != errBadLogin {
				t.Fatalf("got %v, want the one answer every failed login gets", err)
			}
		})
	}
}

// A password hashed with yesterday's parameters is hashed again at the next login.
func TestLogInRehashes(t *testing.T) {
	h, _ := newAuth(t)
	ada, _ := signUp(t, h, "ada")
	before, _ := h.store.UserByEmail(t.Context(), ada.GetEmail())

	h.hasher = password.New(password.Params{Memory: 128, Time: 2, Threads: 1}, 2)
	req := &identityv1.LogInRequest{
		Email: ada.GetEmail(), Password: ada.GetPassword(), OrganizationSlug: ada.GetOrganizationSlug(),
	}
	if _, err := h.LogIn(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	after, _ := h.store.UserByEmail(t.Context(), ada.GetEmail())
	if after.PasswordHash == before.PasswordHash || h.hasher.NeedsRehash(after.PasswordHash) {
		t.Fatalf("the hash wasn't brought up to date: %s", after.PasswordHash)
	}
	if _, err := h.LogIn(t.Context(), req); err != nil {
		t.Fatalf("the new hash doesn't match the old password: %v", err)
	}
}

func TestSessions(t *testing.T) {
	h, _ := newAuth(t)
	ada, session := signUp(t, h, "ada")
	lookup := func(token string) (*identityv1.Session, error) {
		res, err := h.LookupSession(t.Context(), &identityv1.LookupSessionRequest{Token: token})
		return res.GetSession(), err
	}

	found, err := lookup(session.GetToken())
	if err != nil || found.GetUserId() != session.GetUserId() || found.GetEmail() != ada.GetEmail() ||
		found.GetOrganizationId() != session.GetOrganizationId() {
		t.Fatalf("got %v, %v, want Ada's session", found, err)
	}
	if found.GetToken() != "" {
		t.Fatal("a lookup handed the token back")
	}
	// What we store can't be used as a token: it's a hash, and only a hash.
	var stored int
	const count = "SELECT count(*) FROM sessions WHERE token_hash = $1"
	_ = h.store.db.QueryRow(t.Context(), count, []byte(session.GetToken())).Scan(&stored)
	if stored != 0 {
		t.Fatal("the token itself is in the database")
	}

	if _, err := lookup("a-token-we-never-made"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a made-up token: got %v, want not_found", err)
	}

	// A session that ran out an hour ago.
	user, _ := uuid.Parse(session.GetUserId())
	org, _ := uuid.Parse(session.GetOrganizationId())
	old, hash := newToken()
	expired := time.Now().Add(-time.Hour)
	owner := User{ID: user, Email: session.GetEmail()}
	err = h.store.CreateSession(t.Context(), hash, owner, org, expired, evidence{Via: viaPassword})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lookup(old); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("an expired session: got %v, want not_found", err)
	}

	// Log out, and the same token is worth nothing. Logging out twice is fine.
	out := &identityv1.LogOutRequest{Token: session.GetToken()}
	for range 2 {
		if _, err := h.LogOut(t.Context(), out); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := lookup(session.GetToken()); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("after logging out: got %v, want not_found", err)
	}
}

// The links in our two emails, and the token in each.
var (
	linkRE  = regexp.MustCompile(`http://pulse\.test/v1/verify-email\?token=([A-Z2-7]+)`)
	resetRE = regexp.MustCompile(`http://pulse\.test/reset-password\?token=([A-Z2-7]+)`)
)

// The link in the email works once.
func TestVerifyEmail(t *testing.T) {
	h, mail := newAuth(t)
	ada, _ := signUp(t, h, "ada")
	sent := mail.messages(1)
	if len(sent) != 1 {
		t.Fatalf("%d emails went out, want 1", len(sent))
	}
	link := linkRE.FindStringSubmatch(sent[0])
	if link == nil {
		t.Fatalf("no link in the email: %s", sent[0])
	}
	verify := func(token string) error {
		_, err := h.VerifyEmail(t.Context(), &identityv1.VerifyEmailRequest{Token: token})
		return err
	}
	if err := verify("a-token-we-never-made"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a made-up token: got %v, want not_found", err)
	}
	if err := verify(link[1]); err != nil {
		t.Fatal(err)
	}
	if user, _ := h.store.UserByEmail(t.Context(), ada.GetEmail()); user.VerifiedAt == nil {
		t.Fatal("the link was used, and the user still isn't verified")
	}
	if err := verify(link[1]); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("the same link twice: got %v, want not_found", err)
	}
}

// A reset link sets a new password, once, and ends every session the user had.
func TestResetPassword(t *testing.T) {
	h, mail := newAuth(t)
	ada, session := signUp(t, h, "ada")
	ctx := t.Context()

	// Asking is answered the same way, for an account and for an address nobody has.
	for _, email := range []string{"nobody@acme.test", ada.GetEmail()} {
		req := &identityv1.RequestPasswordResetRequest{Email: email}
		if _, err := h.RequestPasswordReset(ctx, req); err != nil {
			t.Fatalf("asking for %s: %v", email, err)
		}
	}
	sent := mail.messages(2) // Ada's welcome, and one reset link
	if len(sent) != 2 {
		t.Fatalf("%d emails went out, want 2", len(sent))
	}
	link := resetRE.FindStringSubmatch(sent[1])
	if link == nil {
		t.Fatalf("no link in the email: %s", sent[1])
	}
	reset := func(password string) error {
		req := &identityv1.ResetPasswordRequest{Token: link[1], NewPassword: password}
		_, err := h.ResetPassword(ctx, req)
		return err
	}
	login := func(password string) error {
		_, err := h.LogIn(ctx, &identityv1.LogInRequest{
			Email: ada.GetEmail(), Password: password, OrganizationSlug: ada.GetOrganizationSlug(),
		})
		return err
	}

	if err := reset("too-short"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a short password: got %v, want invalid_argument", err)
	}
	if err := reset("battery-staple-correct"); err != nil {
		t.Fatal(err)
	}
	if err := login(ada.GetPassword()); err != errBadLogin {
		t.Fatalf("the old password: got %v, want it refused", err)
	}
	if err := login("battery-staple-correct"); err != nil {
		t.Fatalf("the new password: %v", err)
	}
	// Whoever was logged in before the reset isn't any more.
	old := &identityv1.LookupSessionRequest{Token: session.GetToken()}
	if _, err := h.LookupSession(ctx, old); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a session from before the reset: got %v, want not_found", err)
	}
	if err := reset("one-more-new-password"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("the same link twice: got %v, want not_found", err)
	}
}

// A test's organization is gone when the test is: signUp's cleanup deletes it,
// its team, and the work it would have started.
func TestSignUpLeavesNothingBehind(t *testing.T) {
	h, _ := newAuth(t)
	var slug string
	t.Run("sign up", func(t *testing.T) {
		req, _ := signUp(t, h, "ada")
		slug = req.GetOrganizationSlug()
	})
	var n int
	const left = "SELECT count(*) FROM organizations WHERE slug = $1"
	if err := h.store.db.QueryRow(t.Context(), left, slug).Scan(&n); err != nil || n != 0 {
		t.Fatalf("got %d, %v, want the organization gone", n, err)
	}
}
