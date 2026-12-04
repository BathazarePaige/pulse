package billing

import (
	"testing"

	"google.golang.org/protobuf/proto"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Billing says where every subscription stands, once each time it's asked,
// with the price it has: a trial of Pro, at $29.00 a month.
func TestStandingIsAnnouncedWithItsPrice(t *testing.T) {
	s := newStore(t)
	acme, e := signUp(t, s)
	if _, err := trials(s).Handle(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stand(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := announced(t, s, acme, events.Standing); n != 1 {
		t.Fatalf("Acme's standing was announced %d times", n)
	}
	org, _ := tenant.From(acme)
	var payload []byte
	const last = "SELECT payload FROM outbox WHERE tenant_id = $1 AND type = $2 ORDER BY id DESC LIMIT 1"
	if err := s.db.QueryRow(t.Context(), last, org, events.Standing).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var m billingv1.SubscriptionChanged
	if err := proto.Unmarshal(payload, &m); err != nil {
		t.Fatal(err)
	}
	if m.GetStatus() != "trialing" || m.GetAmount() != 2900 || m.GetCurrency() != "USD" ||
		m.GetInterval() != "month" {
		t.Fatalf("the standing says %v", &m)
	}
}
