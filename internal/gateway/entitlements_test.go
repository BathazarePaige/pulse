package gateway

import (
	"encoding/json"
	"testing"

	"github.com/dev-marker/pulse/internal/platform/entitled"
)

// Past what the plan allows is a 402 that names the key, and says a bigger
// plan allows it. The message is the service's own.
func TestPlanLimit(t *testing.T) {
	refusal := entitled.Refuse(entitled.Monitors, "the starter plan allows 5 monitors")
	auth := &fakeAuth{session: ada(true)}
	api := New(quiet, signer, auth, nil, nil, nil, &fakeMonitors{err: refusal}, nil, nil, nil,
		nil, nil, false).Handler()
	body := `{"name": "Shop", "url": "https://shop.acme.test"}`
	rec := call(api, "POST", "/v1/monitors", body, "Cookie", "pulse_session=adas-token")
	var got problem
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 402 || got.Code != "plan_limit" || got.Entitlement != entitled.Monitors ||
		got.Message != "the starter plan allows 5 monitors" || got.Upgrade == "" {
		t.Fatalf("got %d %s, want a 402 for the plan's limit on monitors", rec.Code, rec.Body)
	}
}
