package identity

import (
	"log/slog"
	"testing"
	"time"
	"uuid"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// A session says when billing has suspended its organization, from the next
// lookup on. Each word from billing counts once, and an old word that arrives
// late changes nothing.
func TestSessionsSaySuspended(t *testing.T) {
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
		want bool
	}{
		{word(events.AccountSuspended, now), true},
		{word(events.AccountRestored, now.Add(time.Second)), false},
		{word(events.AccountSuspended, now.Add(-time.Minute)), false}, // late, and old
	}
	for _, step := range steps {
		for range 2 {
			if _, err := consumer.Handle(t.Context(), step.e); err != nil {
				t.Fatal(err)
			}
		}
		res, err := h.LookupSession(t.Context(), lookup)
		if err != nil || res.GetSession().GetSuspended() != step.want {
			got := res.GetSession().GetSuspended()
			t.Fatalf("after %s: suspended %v, %v, want %v", step.e.Type, got, err, step.want)
		}
	}
}
