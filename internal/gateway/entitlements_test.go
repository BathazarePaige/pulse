package gateway

import (
	"encoding/json"
	"testing"

	"github.com/dev-marker/pulse/api"
	"github.com/dev-marker/pulse/internal/platform/entitled"
)

// Past what the plan allows is a 402 that names the key, and says a bigger
// plan allows it. The message is the service's own.
func TestPlanLimit(t *testing.T) {
	refusal := entitled.Refuse(entitled.Monitors, "the starter plan allows 5 monitors")
	auth := &fakeAuth{session: ada(true)}
	gw := New(quiet, signer, Clients{Auth: auth, Monitors: &fakeMonitors{err: refusal}}, false).Handler()
	body := `{"name": "Shop", "url": "https://shop.acme.test"}`
	rec := call(gw, "POST", "/v1/monitors", body, "Cookie", "pulse_session=adas-token")
	var got api.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 402 || got.Type != problems+"plan-limit" || value(got.Entitlement) != entitled.Monitors ||
		value(got.Detail) != "the starter plan allows 5 monitors" || value(got.Upgrade) == "" {
		t.Fatalf("got %d %s, want a 402 for the plan's limit on monitors", rec.Code, rec.Body)
	}
}
