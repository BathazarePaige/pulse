package identity

import (
	"log/slog"
	"testing"
	"time"
	"uuid"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Billing's word on an organization is a move in the table: suspended, and
// active again when it pays. A session says so from the next lookup on. Each
// word counts once, and an old word that arrives late changes nothing.
func TestSuspensionIsAMove(t *testing.T) {
	h, _ := newAuth(t)
	_, ada := signUp(t, h, "ada")
	org, err := uuid.Parse(ada.GetOrganizationId())
	if err != nil {
		t.Fatal(err)
	}
	consumer := events.NewConsumer(nil, h.store.db, "identity-standings", events.Accounts, h.store.Standing,
		slog.New(slog.DiscardHandler))
	word := func(subject string, at time.Time) events.Event {
		return events.Event{ID: uuid.NewV7(), Type: subject, Tenant: org, Time: at}
	}
	lookup := &identityv1.LookupSessionRequest{Token: ada.GetToken()}

	now := time.Now()
	steps := []struct {
		e    events.Event
		want State
	}{
		{word(events.AccountSuspended, now), Suspended},
		{word(events.AccountRestored, now.Add(time.Second)), Active},
		{word(events.AccountSuspended, now.Add(-time.Minute)), Active}, // late, and old
	}
	for _, step := range steps {
		for range 2 {
			if _, err := consumer.Handle(t.Context(), step.e); err != nil {
				t.Fatal(err)
			}
		}
		res, err := h.LookupSession(t.Context(), lookup)
		if got := State(res.GetSession().GetState()); err != nil || got != step.want {
			t.Fatalf("after %s: %s, %v, want %s", step.e.Type, got, err, step.want)
		}
	}
}

// A subscription that ends on its own, canceled at the end of its period or
// written off after an unpaid invoice, closes its organization the same way
// an owner does: closing, and its offboarding written down to start, once.
func TestEndedCloses(t *testing.T) {
	h, _ := newAuth(t)
	_, ada := signUp(t, h, "ada")
	org, _ := uuid.Parse(ada.GetOrganizationId())
	consumer := events.NewConsumer(nil, h.store.db, "identity-subscriptions", events.SubscriptionCanceled,
		h.store.Ended, slog.New(slog.DiscardHandler))
	for range 2 {
		e := events.Event{ID: uuid.NewV7(), Type: events.SubscriptionCanceled, Tenant: org, Time: time.Now()}
		if _, err := consumer.Handle(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	res, err := h.LookupSession(t.Context(), &identityv1.LookupSessionRequest{Token: ada.GetToken()})
	if err != nil || res.GetSession().GetState() != string(Closing) {
		t.Fatalf("got %v, %v, want it closing", res, err)
	}
	var starts int
	const count = `SELECT count(*) FROM workflow_starts
		WHERE organization_id = $1 AND workflow = 'offboarding'`
	if err := h.store.db.QueryRow(t.Context(), count, org).Scan(&starts); err != nil || starts != 1 {
		t.Fatalf("%d offboardings written down, %v, want one", starts, err)
	}
}
