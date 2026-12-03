package pay_test

import (
	"log/slog"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/payfake"
	"github.com/dev-marker/pulse/internal/platform/money"
)

// contract is what billing counts on from any provider: a customer, a way to
// pay from a token, and a charge, each one answered with an ID of the
// provider's own, and a charge in a state billing knows.
func contract(t *testing.T, p pay.Provider) {
	t.Helper()
	org, invoice := uuid.NewV7(), uuid.NewV7()
	customer, err := p.Customer(t.Context(), org, "ada@acme.test")
	if err != nil || !strings.HasPrefix(customer, "cus_") {
		t.Fatalf("a customer: got %q, %v", customer, err)
	}
	method, err := p.Attach(t.Context(), customer, "tok_visa")
	if err != nil || !strings.HasPrefix(method, "pm_") {
		t.Fatalf("a way to pay: got %q, %v", method, err)
	}
	payment, err := p.Charge(t.Context(), pay.Charge{
		Customer: customer, Method: method, Amount: money.New(2900, money.USD),
		Key: invoice.String(), Tenant: org, Invoice: invoice,
	})
	if err != nil || payment.ID == "" {
		t.Fatalf("a charge: got %+v, %v", payment, err)
	}
	switch payment.Status {
	case pay.Pending, pay.Succeeded, pay.Failed:
	default:
		t.Fatalf("a charge in a state billing doesn't know: %q", payment.Status)
	}
	t.Logf("%s, %s, %s %s", customer, method, payment.ID, payment.Status)
}

// payfake, in the test. Its webhook goes nowhere.
func TestPayfakeKeepsTheContract(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	provider := payfake.New("sk_test_contract", "whsec_contract", "http://127.0.0.1:9", quiet)
	srv := httptest.NewServer(provider.Handler())
	t.Cleanup(srv.Close)
	contract(t, pay.NewPayfake(srv.URL, "sk_test_contract"))
}

// Stripe's mock, from Compose. It checks every call against Stripe's own
// description of its API, and keeps nothing: it proves our calls have the
// right shape, and nothing about what Stripe would do with them.
func TestStripeKeepsTheContract(t *testing.T) {
	conn, err := net.DialTimeout("tcp", "localhost:12111", time.Second)
	if err != nil {
		t.Skip("no stripe-mock on localhost:12111, make up starts one")
	}
	conn.Close()
	contract(t, pay.NewStripe("sk_test_placeholder", "http://localhost:12111"))
}
