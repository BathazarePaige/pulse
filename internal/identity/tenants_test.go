package identity

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/durable/durabletest"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/jackc/pgx/v5"
)

// Every move an organization can make, and every one it can't: the whole
// table, both ways.
func TestMoves(t *testing.T) {
	every := []State{SettingUp, Active, Suspended, Closing, Closed, Expired, Failed}
	allowed := map[[2]State]bool{
		{SettingUp, Active}: true, {SettingUp, Failed}: true,
		{Active, Suspended}: true, {Active, Closing}: true,
		{Suspended, Active}: true, {Suspended, Closing}: true,
		{Closing, Closed}: true,
		{Closed, Active}:  true, {Closed, Expired}: true,
	}
	for _, from := range every {
		for _, to := range every {
			if got, want := CanMove(from, to), allowed[[2]State{from, to}]; got != want {
				t.Errorf("%s to %s: got %v, want %v", from, to, got, want)
			}
		}
	}
}

// A step that runs twice makes one move: the second finds the organization
// where it should be. A move that isn't in the table is refused, and changes nothing.
func TestAMoveTwice(t *testing.T) {
	h, _ := newAuth(t)
	_, ada := signUp(t, h, "ada")
	org, _ := uuid.Parse(ada.GetOrganizationId())
	for range 2 {
		if err := h.store.Move(asPulse(t), org, Suspended, "an invoice is unpaid", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.store.Move(asPulse(t), org, Expired, "too soon", time.Now()); err == nil {
		t.Fatal("suspended to expired: allowed")
	}
	var moves []db.OrganizationMove
	err := h.store.inTenant(tenantOf(t, org), func(q *db.Queries, org uuid.UUID) (err error) {
		moves, err = q.ListMoves(t.Context(), org)
		return err
	})
	// set up, then suspended, once.
	if err != nil || len(moves) != 2 || moves[1].ToState != string(Suspended) {
		t.Fatalf("got %+v, %v", moves, err)
	}
}

// A sign-up whose start was written down twice, by a starter that crashed
// before it deleted the row, is still one workflow. And once it's over, a
// start that comes late starts nothing new: one setup per organization, ever.
func TestStartedOnce(t *testing.T) {
	flows := durabletest.Dial(t)
	h, _ := newAuth(t)
	_, ada := signUp(t, h, "ada")
	org, _ := uuid.Parse(ada.GetOrganizationId())
	starter := NewStarter(h.store, flows, Lifetimes{Deadline: time.Hour, Grace: time.Hour}, discard)
	id := tenancy.OnboardingID(org)
	again := func(rows int) {
		t.Helper()
		start := db.AddWorkflowStartParams{OrganizationID: org, Workflow: onboarding, Reason: "signed up"}
		for range rows {
			if err := h.store.q.AddWorkflowStart(t.Context(), start); err != nil {
				t.Fatal(err)
			}
		}
		if err := starter.Round(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	again(2) // the sign-up's row, and the same one again after a crash
	first, err := flows.DescribeWorkflowExecution(t.Context(), id, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := flows.TerminateWorkflow(t.Context(), id, "", "test over"); err != nil {
		t.Fatal(err)
	}
	again(1)
	last, err := flows.DescribeWorkflowExecution(t.Context(), id, "")
	if err != nil {
		t.Fatal(err)
	}
	a, b := first.GetWorkflowExecutionInfo().GetExecution(), last.GetWorkflowExecutionInfo().GetExecution()
	if a.GetRunId() != b.GetRunId() {
		t.Fatalf("a late start made a second run: %s, then %s", a, b)
	}
	var left int
	const rows = "SELECT count(*) FROM workflow_starts WHERE organization_id = $1"
	if err := h.store.db.QueryRow(t.Context(), rows, org).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d starts left, %v", left, err)
	}
}

// grace is a person in two organizations: a member of one, an admin of the
// other. It returns the team, her session in the first, and both organizations.
func grace(t *testing.T) (team, *identityv1.Session, uuid.UUID, uuid.UUID) {
	t.Helper()
	tm := newTeam(t)
	_, ada := signUp(t, tm.auth, "ada")
	_, hedy := signUp(t, tm.auth, "hedy")
	email := "grace-" + uuid.NewV7().String() + "@acme.test"
	session := tm.join(t, tm.invite(t, ada, email, "member"))
	accept := tm.invite(t, hedy, email, "admin")
	if _, err := tm.auth.AcceptInvitation(tm.as(t, session), accept); err != nil {
		t.Fatal(err)
	}
	acme, _ := uuid.Parse(ada.GetOrganizationId())
	globex, _ := uuid.Parse(hedy.GetOrganizationId())
	return tm, session, acme, globex
}

// The list is hers: both her organizations, with her role in each, and
// nobody else's. Ada, as a person, sees only her own.
func TestMyOrganizations(t *testing.T) {
	tm, session, acme, globex := grace(t)
	user, _ := uuid.Parse(session.GetUserId())
	mine, err := tm.auth.store.MyOrganizations(t.Context(), user)
	if err != nil || len(mine) != 2 {
		t.Fatalf("got %d, %v, want two", len(mine), err)
	}
	roles := map[uuid.UUID]string{mine[0].ID: mine[0].Role, mine[1].ID: mine[1].Role}
	if roles[acme] != "member" || roles[globex] != "admin" {
		t.Fatalf("got %v", roles)
	}
	// As somebody else, her rows aren't there, even asked for by her ID.
	const hers = "SELECT count(*) FROM memberships WHERE user_id = $1"
	var seen int
	err = pgx.BeginFunc(t.Context(), tm.auth.store.db, func(tx pgx.Tx) error {
		const as = `SELECT set_config('app.tenant_id', $1, true), set_config('app.user_id', $2, true)`
		if _, err := tx.Exec(t.Context(), as, uuid.Nil().String(), uuid.NewV7().String()); err != nil {
			return err
		}
		return tx.QueryRow(t.Context(), hers, user).Scan(&seen)
	})
	if err != nil || seen != 0 {
		t.Fatalf("another person saw %d of her memberships, %v", seen, err)
	}
	// And with nobody set at all, it's an error, like on every tenant table.
	if err := tm.auth.store.db.QueryRow(t.Context(), hers, user).Scan(&seen); err == nil {
		t.Fatalf("with nobody set, a query read %d of her memberships", seen)
	}
}

// A login with no organization named: one is a session, several is a choice,
// and a wrong password, or an address nobody has, is the same refusal as ever.
func TestLogInWithoutAName(t *testing.T) {
	tm, session, _, _ := grace(t)
	login := func(email, password string) (*identityv1.LogInResponse, error) {
		return tm.auth.LogIn(t.Context(), &identityv1.LogInRequest{Email: email, Password: password})
	}
	res, err := login(session.GetEmail(), "horse-battery-staple")
	if err != nil || res.GetSession() != nil || len(res.GetChoices()) != 2 || res.GetChoiceToken() == "" {
		t.Fatalf("several: got %v, %v", res, err)
	}
	chose, err := tm.auth.ChooseOrganization(t.Context(), &identityv1.ChooseOrganizationRequest{
		ChoiceToken: res.GetChoiceToken(), OrganizationSlug: res.GetChoices()[1].GetSlug(),
	})
	if err != nil || chose.GetSession().GetToken() == "" {
		t.Fatalf("choosing: got %v, %v", chose, err)
	}
	// A choice token is good once.
	_, err = tm.auth.ChooseOrganization(t.Context(), &identityv1.ChooseOrganizationRequest{
		ChoiceToken: res.GetChoiceToken(), OrganizationSlug: res.GetChoices()[0].GetSlug(),
	})
	refused(t, "a choice token twice", err, connect.CodeUnauthenticated)

	_, ada := signUp(t, tm.auth, "ada")
	if res, err := login(ada.GetEmail(), "correct-horse-battery"); err != nil || res.GetSession() == nil {
		t.Fatalf("one: got %v, %v", res, err)
	}
	_, wrong := login(session.GetEmail(), "wrong-horse-battery")
	_, nobody := login("nobody-"+uuid.NewV7().String()+"@acme.test", "horse-battery-staple")
	if wrong == nil || wrong.Error() != nobody.Error() {
		t.Fatalf("a wrong password says %v, and an address nobody has says %v", wrong, nobody)
	}
}

// A switch is a new session in the other organization, without the password,
// and the old one ends. It never gets past that organization's own rules.
func TestSwitch(t *testing.T) {
	tm, session, acme, globex := grace(t)
	res, err := tm.auth.SwitchOrganization(t.Context(), &identityv1.SwitchOrganizationRequest{
		Token: session.GetToken(), OrganizationSlug: slugOf(t, tm, globex),
	})
	if err != nil || res.GetSession().GetOrganizationId() != globex.String() {
		t.Fatalf("got %v, %v", res, err)
	}
	if _, err := tm.auth.store.Session(t.Context(), hashToken(session.GetToken())); err == nil {
		t.Fatal("the old session still works")
	}
	// Grace turns on a second factor. A session that never checked one, like
	// one from Globex's provider, gets a pending token, and a code finishes it.
	as := tm.as(t, res.GetSession())
	enrolled, err := tm.auth.EnrollTOTP(as, &identityv1.EnrollTOTPRequest{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = tm.auth.ConfirmTOTP(as, &identityv1.ConfirmTOTPRequest{
		Code: codeAt(t, enrolled.GetSecret(), time.Now().Add(-30*time.Second)),
	})
	if err != nil {
		t.Fatal(err)
	}
	fromSSO, hash := newToken()
	user, _ := uuid.Parse(session.GetUserId())
	hour := time.Now().Add(time.Hour)
	grace := User{ID: user, Email: session.GetEmail()}
	err = tm.auth.store.CreateSession(t.Context(), hash, grace, globex, hour, evidence{Via: viaSSO})
	if err != nil {
		t.Fatal(err)
	}
	half, err := tm.auth.SwitchOrganization(t.Context(), &identityv1.SwitchOrganizationRequest{
		Token: fromSSO, OrganizationSlug: slugOf(t, tm, acme),
	})
	if err != nil || half.GetSession() != nil || half.GetPendingToken() == "" {
		t.Fatalf("a switch with no second factor: got %v, %v", half, err)
	}

	// Acme requires single sign-on now. A password got her into Globex, so she
	// goes through Acme's provider, like at a login.
	err = tm.auth.store.SetSSO(tenantOf(t, acme), SSOConnection{
		Issuer: "https://idp.acme.test", ClientID: "pulse", ClientSecret: "a-secret",
		DefaultRole: Role{Name: "member"}, Enforced: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = tm.auth.SwitchOrganization(t.Context(), &identityv1.SwitchOrganizationRequest{
		Token: res.GetSession().GetToken(), OrganizationSlug: slugOf(t, tm, acme),
	})
	refused(t, "a switch into single sign-on", err, connect.CodePermissionDenied)
	// And an organization she isn't in is one that doesn't exist.
	_, err = tm.auth.SwitchOrganization(t.Context(), &identityv1.SwitchOrganizationRequest{
		Token: res.GetSession().GetToken(), OrganizationSlug: "not-hers",
	})
	refused(t, "a switch to somebody else's", err, connect.CodeNotFound)
}

// discard is a logger for tests that don't read the log.
var discard = slog.New(slog.DiscardHandler)

// asPulse is a context in which Pulse itself makes a move, as a workflow would.
func asPulse(t *testing.T) context.Context {
	return audit.AsPulse(t.Context(), "a test")
}

// tenantOf is a context that works as org, as Pulse itself.
func tenantOf(t *testing.T, org uuid.UUID) context.Context {
	return audit.AsPulse(tenant.With(t.Context(), org), "test")
}

// slugOf is the slug of an organization.
func slugOf(t *testing.T, tm team, org uuid.UUID) string {
	t.Helper()
	row, err := tm.auth.store.q.GetOrganization(t.Context(), org)
	if err != nil {
		t.Fatal(err)
	}
	return row.Slug
}

// A key works while its organization is active, says so while it's
// suspended, and is no key at all once it's closing or closed. Brought back,
// it works again: nothing about the key itself changed.
func TestKeysFollowTheState(t *testing.T) {
	h, ada := newKeys(t)
	secret := makeKey(t, h, ada, authz.MonitorsRead).GetSecret()
	org, _ := tenant.From(ada)
	steps := []struct {
		to               State
		found, suspended bool
	}{
		{Suspended, true, true}, {Closing, false, false}, {Closed, false, false}, {Active, true, false},
	}
	for _, step := range steps {
		if err := h.store.Move(asPulse(t), org, step.to, "a test", time.Now()); err != nil {
			t.Fatal(err)
		}
		res, err := lookup(h, secret)
		if found := err == nil; found != step.found || res.GetSuspended() != step.suspended {
			t.Fatalf("%s: got %v, %v", step.to, res, err)
		}
	}
}

// A weekly report goes to an organization that's active, and to no other: a
// suspended one's monitors are off the schedule, and a closed one is gone.
func TestOnlyActiveOrganizationsGetReports(t *testing.T) {
	h, _ := newAuth(t)
	var orgs []uuid.UUID
	for _, name := range []string{"ada", "bea", "cy"} {
		_, s := signUp(t, h, name)
		org, _ := uuid.Parse(s.GetOrganizationId())
		orgs = append(orgs, org)
	}
	moves := []struct {
		org uuid.UUID
		to  State
	}{{orgs[1], Suspended}, {orgs[2], Closing}}
	for _, m := range moves {
		if err := h.store.Move(asPulse(t), m.org, m.to, "for the test", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	got, err := NewSteps(h.store, nil, Links{}).Reportable(t.Context(), uuid.Nil(), 100000)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, false, false} {
		if slices.Contains(got, orgs[i]) != want {
			t.Errorf("organization %d gets a report: %v, want %v", i, !want, want)
		}
	}
}
