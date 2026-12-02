package monitor

import (
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A suspended organization's monitors come off the schedule, and go back on
// when it's restored, all but the one it paused itself. Each word from billing
// counts once, and an old word that arrives late changes nothing.
func TestStandings(t *testing.T) {
	h := newHandler(t)
	acme := as(t, h)
	org, _ := tenant.From(acme)
	shop, _ := valid(Settings{Name: "Acme's shop", URL: "https://shop.acme.test"})
	api, _ := valid(Settings{Name: "Acme's API", URL: "https://api.acme.test"})
	running, err := h.store.Create(acme, shop, plenty)
	if err != nil {
		t.Fatal(err)
	}
	paused, err := h.store.Create(acme, api, plenty)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.SetPaused(acme, paused.ID, true); err != nil {
		t.Fatal(err)
	}
	consumer := events.NewConsumer(nil, h.store.db, "monitor-standings", events.Accounts, h.store.Standing,
		slog.New(slog.DiscardHandler))
	word := func(subject string, at time.Time) events.Event {
		return events.Event{ID: uuid.NewV7(), Type: subject, Tenant: org, Time: at}
	}
	scheduled := func(want ...bool) {
		t.Helper()
		_, _, a := placeOf(t, h, running.ID)
		_, _, b := placeOf(t, h, paused.ID)
		if a != want[0] || b != want[1] {
			t.Fatalf("on the schedule: running %v, paused %v, want %v", a, b, want)
		}
	}

	now := time.Now()
	suspended := word(events.AccountSuspended, now)
	restored := word(events.AccountRestored, now.Add(time.Second))
	for range 2 {
		if _, err := consumer.Handle(t.Context(), suspended); err != nil {
			t.Fatal(err)
		}
	}
	scheduled(false, false)
	for range 2 {
		if _, err := consumer.Handle(t.Context(), restored); err != nil {
			t.Fatal(err)
		}
	}
	scheduled(true, false)
	late := word(events.AccountSuspended, now.Add(-time.Minute))
	if _, err := consumer.Handle(t.Context(), late); err != nil {
		t.Fatal(err)
	}
	scheduled(true, false)
}
