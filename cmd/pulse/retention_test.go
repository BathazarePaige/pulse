package main

import (
	"testing"

	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/idempotency"
	"github.com/dev-marker/pulse/internal/platform/retention"
)

// rule is one service's rule for one table.
func rule(t *testing.T, service, table string) retention.Rule {
	t.Helper()
	for _, p := range policies {
		for _, r := range p.Rules {
			if p.Service == service && r.Table == table {
				return r
			}
		}
	}
	t.Fatalf("%s has no rule for %s", service, table)
	return retention.Rule{}
}

// Some periods aren't a choice: they follow from another one. Each is
// checked here against what it depends on, so changing one without the
// other fails the build.
func TestPeriodsThatDependOnEachOther(t *testing.T) {
	// A record that an event was handled must outlive the longest time the
	// stream can send that event again, or a redelivery runs a second time.
	for _, p := range policies {
		for _, r := range p.Rules {
			if r.Table == "processed_events" && r.Keep <= events.Kept {
				t.Errorf("%s forgets a handled event after %s, and the stream keeps it %s",
					p.Service, r.Keep, events.Kept)
			}
		}
	}
	// An idempotency key is kept as long as the API promises to replay it.
	if keys := rule(t, "monitor", "idempotency_keys"); keys.Keep < idempotency.Keep {
		t.Errorf("idempotency keys go after %s, and the API promises %s", keys.Keep, idempotency.Keep)
	}
	// A webhook message stays in the log while it can still be retried, and
	// while its endpoint may yet be turned off and recovered.
	cfg, err := config.Load("notify", "", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	last := cfg.WebhookDisable
	for _, wait := range cfg.WebhookRetries {
		last += wait
	}
	for _, table := range []string{"webhook_messages", "webhook_deliveries", "webhook_attempts"} {
		if log := rule(t, "notify", table); log.Keep <= last {
			t.Errorf("%s goes after %s, and a message can be retried for %s", table, log.Keep, last)
		}
	}
	// A session is dated by when it expires, never by when it began: no
	// session that still works can be pruned, however long it lives.
	if s := rule(t, "identity", "sessions"); s.Column != "expires_at" || s.Keep < 0 {
		t.Errorf("sessions are pruned by %s, %s after", s.Column, s.Keep)
	}
}
