package gateway

import (
	"context"
	"strings"
	"testing"
	"uuid"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/gen/pulse/billing/v1/billingv1connect"
	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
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

// lifecycle is identity's side of a tenant's life: every call answers.
type lifecycle struct {
	identityv1connect.LifecycleServiceClient
}

func (lifecycle) GetOrganizationState(
	context.Context, *identityv1.GetOrganizationStateRequest,
) (*identityv1.GetOrganizationStateResponse, error) {
	return &identityv1.GetOrganizationStateResponse{Organization: &identityv1.OrganizationState{}}, nil
}

func (lifecycle) ListMyOrganizations(
	context.Context, *identityv1.ListMyOrganizationsRequest,
) (*identityv1.ListMyOrganizationsResponse, error) {
	return &identityv1.ListMyOrganizationsResponse{}, nil
}

func (lifecycle) CloseOrganization(
	context.Context, *identityv1.CloseOrganizationRequest,
) (*identityv1.CloseOrganizationResponse, error) {
	return &identityv1.CloseOrganizationResponse{Organization: &identityv1.OrganizationState{}}, nil
}

func (lifecycle) ReopenOrganization(
	context.Context, *identityv1.ReopenOrganizationRequest,
) (*identityv1.ReopenOrganizationResponse, error) {
	return &identityv1.ReopenOrganizationResponse{Organization: &identityv1.OrganizationState{}}, nil
}

// What each state of an organization lets a session do, route by route, and
// what every other route answers instead, before any service hears of it.
func TestWhatEachStateAllows(t *testing.T) {
	monitor := "/v1/monitors/" + uuid.NewV7().String() + "/checks"
	tests := []struct {
		state  string
		routes map[string]int
	}{
		{"active", map[string]int{
			"GET /v1/me": 200, "GET /v1/subscription": 200, "POST /v1/organization/close": 202,
		}},
		{"setting_up", map[string]int{
			"GET /v1/me": 200, "GET /v1/organization": 200, "GET /v1/organizations": 200,
			"GET /v1/subscription": 409, "GET /v1/monitors": 409,
		}},
		{"suspended", map[string]int{
			"GET /v1/me": 200, "GET /v1/subscription": 200, "GET /v1/invoices": 200,
			"GET /v1/invoices/an-invoice": 200, "PUT /v1/payment-method": 204, "GET /v1/monitors": 402,
			"POST /v1/monitors": 402, "POST " + monitor: 402, "GET /v1/members": 402,
			"POST /v1/invitations": 402, "PUT /v1/subscription/price": 402,
			"POST /v1/subscription/cancel": 402, "POST /v1/organization/close": 202,
			"POST /v1/organization/reopen": 402,
		}},
		{"closing", map[string]int{
			"GET /v1/organization": 200, "GET /v1/invoices": 403, "GET /v1/monitors": 403,
		}},
		{"closed", map[string]int{
			"GET /v1/organization": 200, "POST /v1/organization/reopen": 202, "GET /v1/invoices": 200,
			"PUT /v1/payment-method": 204, "GET /v1/monitors": 403, "GET /v1/members": 403,
			"POST /v1/organization/close": 403, "POST /v1/exports": 202, "GET /v1/exports": 200,
		}},
		{"expired", map[string]int{
			"GET /v1/me": 200, "POST /v1/organization/reopen": 403, "GET /v1/monitors": 403,
		}},
		{"failed", map[string]int{
			"GET /v1/organizations": 200, "GET /v1/monitors": 403, "GET /v1/invoices": 403,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.state, func(t *testing.T) {
			session := ada(true)
			session.State = tt.state
			c := Clients{Auth: &fakeAuth{session: session}, Billing: owing{}, Lifecycle: lifecycle{},
				Exports: shelf{}}
			api := New(quiet, signer, c, false).Handler()
			for route, want := range tt.routes {
				method, path, _ := strings.Cut(route, " ")
				body := `{"token":"tok_visa"}`
				if strings.HasSuffix(path, "/close") {
					body = `{"confirm":"acme"}`
				}
				rec := call(api, method, path, body, "Cookie", "pulse_session=adas-token")
				if rec.Code != want {
					t.Errorf("%s: got %d %s, want %d", route, rec.Code, rec.Body, want)
				}
			}
		})
	}
}
