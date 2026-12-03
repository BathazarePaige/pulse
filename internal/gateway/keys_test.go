package gateway

import (
	"context"
	"strings"
	"testing"
	"uuid"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

// fakeKeys stands in for identity's APIKeyService. It knows one key.
type fakeKeys struct {
	identityv1connect.APIKeyServiceClient // the calls these tests don't make
	org                                   string
	suspended                             bool
}

const (
	theKey    = "pulse_k3j9x7m2q4ab_ZT5SSGKCLDE4T4NWOI7LUSB6XA"
	thePrefix = "pulse_k3j9x7m2q4ab"
)

func (f *fakeKeys) LookupAPIKey(
	_ context.Context, req *identityv1.LookupAPIKeyRequest,
) (*identityv1.LookupAPIKeyResponse, error) {
	if req.GetKey() != theKey {
		return nil, coded(connect.CodeNotFound, "no such API key")
	}
	return &identityv1.LookupAPIKeyResponse{
		OrganizationId: f.org, Prefix: thePrefix, Scopes: []string{authz.MonitorsRead},
		Suspended: f.suspended,
	}, nil
}

// A key becomes the same kind of token a session does: its organization, the
// key as the subject, and its scopes as the permissions. The monitor service
// can't tell the difference, and doesn't need to.
func TestAPIKeyToken(t *testing.T) {
	keys, monitors := &fakeKeys{org: uuid.NewV7().String()}, &fakeMonitors{}
	clients := Clients{Auth: &fakeAuth{}, Keys: keys, Monitors: monitors}
	gw := New(quiet, signer, clients, false).Handler()

	rec := call(gw, "GET", "/v1/monitors", "", "Authorization", "Bearer "+theKey)
	if rec.Code != 200 {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	claims, err := authn.NewVerifier(signer.Keys()).Verify(t.Context(), authn.Token(monitors.ctx))
	if err != nil || claims.Tenant.String() != keys.org || claims.Subject != "key:"+thePrefix ||
		!claims.Key() || len(claims.Permissions) != 1 || claims.Permissions[0] != authz.MonitorsRead {
		t.Fatalf("the token says %+v (%v), want the key's organization, prefix and scopes", claims, err)
	}

	// A key that isn't valid gets a 401, and the service never hears of it.
	for _, bad := range []string{"pulse_k3j9x7m2q4ab_WRONG", theKey[:30], "nonsense"} {
		monitors.ctx = nil
		rec := call(gw, "GET", "/v1/monitors", "", "Authorization", "Bearer "+bad)
		if rec.Code != 401 || monitors.ctx != nil || !strings.Contains(rec.Body.String(), "isn't valid") {
			t.Errorf("%s: got %d %s", bad, rec.Code, rec.Body)
		}
	}
}

// A key can't reach a route that's for people, and a suspended organization's
// keys get the same 402 its people do.
func TestAPIKeyLimits(t *testing.T) {
	keys := &fakeKeys{org: uuid.NewV7().String()}
	clients := Clients{Auth: &fakeAuth{}, Keys: keys, Monitors: &fakeMonitors{}}
	gw := New(quiet, signer, clients, false).Handler()
	for _, route := range []string{"GET /v1/inbox", "GET /v1/api-keys", "POST /v1/api-keys", "GET /v1/me"} {
		method, path, _ := strings.Cut(route, " ")
		rec := call(gw, method, path, "", "Authorization", "Bearer "+theKey)
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), "not API keys") {
			t.Errorf("%s with a key: got %d %s", route, rec.Code, rec.Body)
		}
	}
	keys.suspended = true
	rec := call(gw, "GET", "/v1/monitors", "", "Authorization", "Bearer "+theKey)
	if rec.Code != 402 || !strings.Contains(rec.Body.String(), problems+"payment-required") {
		t.Fatalf("a suspended organization's key: got %d %s", rec.Code, rec.Body)
	}
}
