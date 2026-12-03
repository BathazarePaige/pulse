package notify

import (
	"strings"
	"testing"
	"time"
)

// Every template, rendered with the data its kind is given. A field a
// template asks for and the data doesn't have fails here, not in an inbox.
func TestEveryTemplateRenders(t *testing.T) {
	at := time.Date(2026, 12, 3, 3, 12, 40, 0, time.UTC)
	shop := Alert{Name: "shop", Error: "answered 503, and up means a 2xx", Since: at,
		DownFor: 7 * time.Minute}
	many := Alerts{Org: "Acme Inc"}
	for range 52 {
		many.Monitors = append(many.Monitors, shop)
	}
	link := Link{Link: "http://localhost:8080/v1/verify-email?token=T0KEN", Expires: at}
	samples := []struct {
		name    string
		data    any
		subject string
	}{
		{"monitor_down", Alerts{Org: "Acme Inc", Monitors: []Alert{shop}}, "Acme Inc: shop is down"},
		{"monitor_down", many, "Acme Inc: 52 monitors are down"},
		{"monitor_up", Alerts{Org: "Acme Inc", Monitors: []Alert{shop}}, "Acme Inc: shop is back up"},
		{"monitor_up", many, "Acme Inc: 52 monitors are back up"},
		{"quota_reached", Quota{Org: "Acme Inc", Percent: 80, Used: 48, Included: 60, Resets: at},
			"Acme Inc has used 80% of its checks"},
		{"quota_reached", Quota{Org: "Acme Inc", Percent: 100, Used: 60, Included: 60, Hard: true,
			Resets: at},
			"Acme Inc has used all of its checks"},
		{"payment_failed", Payment{Org: "Acme Inc", Invoice: 7, Attempt: 1, NextAttempt: at},
			"We couldn't take your payment for Acme Inc"},
		{"payment_failed", Payment{Org: "Acme Inc", Invoice: 7, Attempt: 4, SuspendAt: at},
			"Final notice: Acme Inc will be suspended"},
		{"account_suspended", Org{Org: "Acme Inc"}, "Acme Inc is suspended"},
		{"account_restored", Org{Org: "Acme Inc"}, "Thank you, Acme Inc is all paid up"},
		{"welcome", Org{Org: "Acme Inc"}, "Welcome to Pulse, Acme Inc"},
		{"setup_failed", Org{Org: "Acme Inc"}, "We couldn't set up Acme Inc"},
		{"account_closed", Kept{Org: "Acme Inc", Until: at}, "Acme Inc is closed"},
		{"verify_email", link, "Confirm your email for Pulse"},
		{"reset_password", link, "Reset your Pulse password"},
		{"invitation", Invite{Org: "Acme Inc", By: "ada@acme.test", Link: link.Link, Expires: at},
			"Join Acme Inc on Pulse"},
		{"endpoint_disabled", Endpoint{Org: "Acme Inc", URL: "https://hooks.acme.test/pulse",
			Why: "it answered 410 Gone"}, "Acme Inc: a webhook endpoint is turned off"},
	}
	for _, s := range samples {
		t.Run(s.name, func(t *testing.T) {
			m, err := render(s.name, s.data)
			if err != nil {
				t.Fatal(err)
			}
			if m.Subject != s.subject || strings.Contains(m.HTML+m.Text, "<no value>") ||
				!strings.Contains(m.HTML, "Pulse, watching your sites.") || strings.TrimSpace(m.Text) == "" {
				t.Fatalf("got %q,\n%s\n%s", m.Subject, m.Text, m.HTML)
			}
		})
	}
}

// A template that asks for a field its data doesn't have is an error.
func TestMissingFieldIsAnError(t *testing.T) {
	if _, err := render("monitor_down", Org{Org: "Acme Inc"}); err == nil {
		t.Fatal("an alert rendered without any monitors")
	}
}
