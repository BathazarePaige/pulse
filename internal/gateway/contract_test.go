package gateway

import (
	"net/http"
	"strings"
	"testing"
	"uuid"

	"github.com/dev-marker/pulse/api"
)

// Every operation in the contract is served, at its path and with its method,
// behind a key or a session. None is missing, and none answers the router's 404 or 405.
func TestEveryOperationIsServed(t *testing.T) {
	gw := New(quiet, signer, Clients{Auth: &fakeAuth{}}, false).Handler()
	doc := loadContract()
	for path, item := range doc.Paths.Map() {
		for method := range item.Operations() {
			path := strings.ReplaceAll(path, "{monitor_id}", uuid.NewV7().String())
			rec := call(gw, method, path, "")
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s: got %d %s, want 401 without a key", method, path, rec.Code, rec.Body)
			}
		}
	}
	rec := call(gw, "GET", "/v1/openapi.yaml", "")
	if rec.Code != 200 || rec.Body.String() != string(api.OpenAPI) {
		t.Fatalf("the contract itself: got %d", rec.Code)
	}
}

// A body that doesn't match the contract is turned away before any service
// hears of it, with every field that's wrong, and why.
func TestRequestsMatchTheContract(t *testing.T) {
	monitors := &fakeMonitors{}
	clients := Clients{Auth: &fakeAuth{session: ada(true)}, Monitors: monitors}
	gw := New(quiet, signer, clients, false).Handler()
	body := `{"name": 5, "url": "ftp://files.acme.test", "interval_seconds": 5, "colour": "red"}`
	rec := call(gw, "POST", "/v1/monitors", body, "Cookie", "pulse_session=adas-token")
	wrong := []string{`"field":"name"`, `"field":"url"`, `"field":"interval_seconds"`, `colour`}
	for _, want := range wrong {
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), want) || monitors.ctx != nil {
			t.Fatalf("got %d %s, want %s in it", rec.Code, rec.Body, want)
		}
	}
	rec = call(gw, "GET", "/v1/monitors?limit=500", "", "Cookie", "pulse_session=adas-token")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), `"field":"limit"`) {
		t.Fatalf("a page of 500: got %d %s", rec.Code, rec.Body)
	}
}

// An operation the contract marks deprecated says so on every answer, with the
// contract's own dates. One that isn't says nothing.
func TestDeprecatedOperation(t *testing.T) {
	gw := New(quiet, signer, Clients{Auth: &fakeAuth{}}, false).Handler()
	path := "/v1/monitors/" + uuid.NewV7().String()
	rec := call(gw, "PUT", path, `{"name":"Shop","url":"https://shop.acme.test"}`)
	if rec.Header().Get("Deprecation") != "@1797897600" ||
		rec.Header().Get("Sunset") != "Fri, 31 Dec 2027 23:59:59 GMT" {
		t.Fatalf("PUT: got the headers %v", rec.Header())
	}
	if rec := call(gw, "PATCH", path, `{"name":"Shop"}`); rec.Header().Get("Deprecation") != "" {
		t.Fatalf("PATCH says it's deprecated: %v", rec.Header())
	}
}

// Every operation in the contract promises, on every answer that works, how
// the buckets stand, and a 429 for when one is empty. A new operation that
// forgets either one fails here, before any client trusts it.
func TestEveryOperationIsLimited(t *testing.T) {
	doc := loadContract()
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			for status, res := range op.Responses.Map() {
				for _, h := range []string{"RateLimit-Policy", "RateLimit"} {
					if strings.HasPrefix(status, "2") && res.Value.Headers[h] == nil {
						t.Errorf("%s %s: its %s doesn't say %s", method, path, status, h)
					}
				}
			}
			res := op.Responses.Value("429")
			if res == nil || res.Ref != "#/components/responses/TooManyRequests" {
				t.Errorf("%s %s: no 429", method, path)
			}
		}
	}
	// A create takes an Idempotency-Key, and says when its answer is a replay.
	create := doc.Paths.Value("/v1/monitors").Post
	if create.Parameters.GetByInAndName("header", "Idempotency-Key") == nil ||
		create.Responses.Value("201").Value.Headers["Idempotent-Replayed"] == nil {
		t.Error("POST /v1/monitors: no Idempotency-Key, or no Idempotent-Replayed")
	}
}
