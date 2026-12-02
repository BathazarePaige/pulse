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
	api := New(quiet, signer, &fakeAuth{session: session}, nil, nil, nil, nil, billing, false).Handler()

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
