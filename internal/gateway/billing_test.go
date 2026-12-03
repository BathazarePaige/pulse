package gateway

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/gen/pulse/billing/v1/billingv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

// fakeBilling stands in for the billing service. It answers every call with
// err, and keeps the context and the price of the last one.
type fakeBilling struct {
	billingv1connect.BillingServiceClient // the calls these tests don't make
	err                                   error
	ctx                                   context.Context
	price                                 string
	event                                 *billingv1.ReceivePaymentEventRequest
}

func (f *fakeBilling) ListPlans(
	ctx context.Context, _ *billingv1.ListPlansRequest,
) (*billingv1.ListPlansResponse, error) {
	f.ctx = ctx
	usd := &billingv1.Money{Amount: 2900, Currency: "USD"}
	monthly := &billingv1.Price{Id: "pro-monthly", Interval: "month", Amount: usd}
	return &billingv1.ListPlansResponse{Plans: []*billingv1.Plan{
		{Id: "pro", Name: "Pro", Prices: []*billingv1.Price{monthly}},
	}}, f.err
}

func (f *fakeBilling) PreviewChange(
	ctx context.Context, req *billingv1.PreviewChangeRequest,
) (*billingv1.PreviewChangeResponse, error) {
	f.ctx, f.price = ctx, req.GetPriceId()
	cents := func(n int64) *billingv1.Money { return &billingv1.Money{Amount: n, Currency: "USD"} }
	return &billingv1.PreviewChangeResponse{Change: &billingv1.Change{
		PriceId: req.GetPriceId(), Credit: cents(1964), Charge: cents(6706), Total: cents(4742),
	}}, f.err
}

// The plans are for anybody, with no session. A preview needs Ada's session,
// and the billing service gets a token with her tenant in it.
func TestBillingRoutes(t *testing.T) {
	session := ada(true)
	billing := &fakeBilling{}
	api := New(quiet, signer, &fakeAuth{session: session}, nil, nil, nil, nil, billing, nil, nil,
		nil, nil, false).Handler()

	rec := call(api, "GET", "/v1/plans", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"amount":2900,"currency":"USD"`) {
		t.Fatalf("the plans, with no session: got %d %s", rec.Code, rec.Body)
	}

	const body = `{"price":"business-monthly"}`
	billing.ctx = nil
	if rec := call(api, "POST", "/v1/subscription/preview", body); rec.Code != 401 || billing.ctx != nil {
		t.Fatalf("without a session: got %d, and the service was called: %v", rec.Code, billing.ctx != nil)
	}
	rec = call(api, "POST", "/v1/subscription/preview", body, "Cookie", "pulse_session=adas-token")
	if rec.Code != 200 || billing.price != "business-monthly" ||
		!strings.Contains(rec.Body.String(), `"total":{"amount":4742,"currency":"USD"}`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	claims, err := authn.NewVerifier(signer.Keys()).Verify(t.Context(), authn.Token(billing.ctx))
	if err != nil || claims.Tenant.String() != session.GetOrganizationId() {
		t.Fatalf("the token says %+v (%v), want Ada's organization", claims, err)
	}

	// What billing refuses comes back with its status, word for word.
	billing.err = coded(connect.CodePermissionDenied, "this needs the permission billing:manage")
	rec = call(api, "POST", "/v1/subscription/preview", body, "Cookie", "pulse_session=adas-token")
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "billing:manage") {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

func (f *fakeBilling) ReceivePaymentEvent(
	ctx context.Context, req *billingv1.ReceivePaymentEventRequest,
) (*billingv1.ReceivePaymentEventResponse, error) {
	f.ctx, f.event = ctx, req
	return &billingv1.ReceivePaymentEventResponse{}, f.err
}

// The provider's server calls the webhook with no session, and none of the
// headers a browser adds, so the cross-origin protection lets it through. The
// body reaches billing byte for byte, with its signature. A page on another
// site that tries the same is stopped.
func TestPaymentWebhook(t *testing.T) {
	billing := &fakeBilling{}
	api := New(quiet, signer, &fakeAuth{}, nil, nil, nil, nil, billing, nil, nil,
		nil, nil, false).Handler()

	const body = `{"id": "evt_1",  "type": "charge.succeeded"}`
	rec := call(api, "POST", "/v1/webhooks/payfake", body, "Payfake-Signature", "t=1,v1=ab")
	if got := billing.event; rec.Code != 200 || string(got.GetPayload()) != body ||
		got.GetSignature() != "t=1,v1=ab" || got.GetProvider() != "payfake" {
		t.Fatalf("got %d, and billing got %v", rec.Code, got)
	}

	billing.event = nil
	rec = call(api, "POST", "/v1/webhooks/payfake", body, "Sec-Fetch-Site", "cross-site")
	if rec.Code != 403 || billing.event != nil {
		t.Fatalf("from another site: got %d, and billing got %v", rec.Code, billing.event)
	}
}
