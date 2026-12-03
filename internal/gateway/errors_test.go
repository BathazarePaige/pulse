package gateway

import (
	"encoding/json"
	"errors"
	"testing"

	"connectrpc.com/connect"

	"github.com/dev-marker/pulse/api"
)

// Every error is a problem document: the kind's type, title and status, what
// went wrong, where, and the request's ID. A path nobody registered, and a
// method a path doesn't take, are problems too.
func TestProblems(t *testing.T) {
	tests := []struct {
		name         string
		err          error // what the monitor service answers
		method, path string
		status       int
		kind         string
		detail       string
	}{
		{"a refusal", coded(connect.CodePermissionDenied, "this needs the permission monitors:write"),
			"GET", "/v1/monitors", 403, "forbidden", "this needs the permission monitors:write"},
		{"no such monitor", coded(connect.CodeNotFound, "no such monitor"),
			"GET", "/v1/monitors", 404, "not-found", "no such monitor"},
		{"invalid", coded(connect.CodeInvalidArgument, "name must be 1 to 100 characters"),
			"GET", "/v1/monitors", 400, "invalid-request", "name must be 1 to 100 characters"},
		{"a bug", errors.New("nil pointer"), "GET", "/v1/monitors", 500, "internal", ""},
		{"a path nobody made", nil, "GET", "/v1/monitor", 404, "not-found",
			"there's nothing at /v1/monitor"},
		{"a method it doesn't take", nil, "PUT", "/v1/monitors", 405, "method-not-allowed",
			"PUT isn't one of GET, HEAD, POST"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			auth := &fakeAuth{session: ada(true)}
			clients := Clients{Auth: auth, Monitors: &fakeMonitors{err: tt.err}}
			gw := New(quiet, signer, clients, false).Handler()
			rec := call(gw, tt.method, tt.path, "", "Cookie", "pulse_session=adas-token")
			var p api.Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatalf("not JSON: %s", rec.Body)
			}
			if rec.Code != tt.status || rec.Header().Get("Content-Type") != "application/problem+json" ||
				p.Type != problems+tt.kind || p.Status != tt.status || p.Title == "" ||
				value(p.Detail) != tt.detail || value(p.Instance) != tt.path ||
				value(p.RequestId) != rec.Header().Get("X-Request-Id") {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
		})
	}
}
