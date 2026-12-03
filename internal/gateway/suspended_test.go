package gateway

import (
	"context"
	"strings"
	"testing"
	"uuid"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/gen/pulse/billing/v1/billingv1connect"
)

// owing is billing for an organization that owes us. It answers the calls that
// help it pay, and no others.
type owing struct {
	billingv1connect.BillingServiceClient
}

func (owing) GetSubscription(
	context.Context, *billingv1.GetSubscriptionRequest,
) (*billingv1.GetSubscriptionResponse, error) {
	sub := &billingv1.Subscription{Status: "past_due"}
	return &billingv1.GetSubscriptionResponse{Subscription: sub}, nil
}

func (owing) ListInvoices(
	context.Context, *billingv1.ListInvoicesRequest,
) (*billingv1.ListInvoicesResponse, error) {
	return &billingv1.ListInvoicesResponse{}, nil
}

func (owing) GetInvoice(
	context.Context, *billingv1.GetInvoiceRequest,
) (*billingv1.GetInvoiceResponse, error) {
	return &billingv1.GetInvoiceResponse{Invoice: &billingv1.Invoice{Status: "open"}}, nil
}

func (owing) AttachPaymentMethod(
	context.Context, *billingv1.AttachPaymentMethodRequest,
) (*billingv1.AttachPaymentMethodResponse, error) {
	return &billingv1.AttachPaymentMethodResponse{}, nil
}

// A suspended organization can still see who it is, what it owes, and pay it.
// Every other route answers 402, before any service hears of the request.
func TestSuspendedOrganization(t *testing.T) {
	session := ada(true)
	session.Suspended = true
	api := New(quiet, signer, Clients{Auth: &fakeAuth{session: session}, Billing: owing{}}, false).Handler()
	tests := []struct {
		route string
		want  int
	}{
		{"GET /v1/me", 200},
		{"GET /v1/subscription", 200},
		{"GET /v1/invoices", 200},
		{"GET /v1/invoices/an-invoice", 200},
		{"PUT /v1/payment-method", 204},
		{"GET /v1/monitors", 402},
		{"POST /v1/monitors", 402},
		{"POST /v1/monitors/" + uuid.NewV7().String() + "/checks", 402},
		{"GET /v1/members", 402},
		{"POST /v1/invitations", 402},
		{"PUT /v1/subscription/price", 402},
		{"POST /v1/subscription/cancel", 402},
	}
	for _, tt := range tests {
		method, path, _ := strings.Cut(tt.route, " ")
		rec := call(api, method, path, `{"token":"tok_visa"}`, "Cookie", "pulse_session=adas-token")
		paymentRequired := strings.Contains(rec.Body.String(), "payment-required")
		if rec.Code != tt.want || tt.want == 402 && !paymentRequired {
			t.Errorf("%s: got %d %s, want %d", tt.route, rec.Code, rec.Body, tt.want)
		}
	}
}
