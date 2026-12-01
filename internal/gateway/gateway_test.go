package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

// fakeOrgs stands in for identity. Every call answers with err, or with one organization.
type fakeOrgs struct {
	err   error
	calls int
}

var acme = &identityv1.Organization{
	Id: "0198-acme", Name: "Acme Inc", Slug: "acme", CreatedAt: timestamppb.Now(),
}

func (f *fakeOrgs) CreateOrganization(
	context.Context, *identityv1.CreateOrganizationRequest,
) (*identityv1.CreateOrganizationResponse, error) {
	f.calls++
	return &identityv1.CreateOrganizationResponse{Organization: acme}, f.err
}

func (f *fakeOrgs) GetOrganization(
	context.Context, *identityv1.GetOrganizationRequest,
) (*identityv1.GetOrganizationResponse, error) {
	f.calls++
	return &identityv1.GetOrganizationResponse{Organization: acme}, f.err
}

func coded(code connect.Code, msg string) error {
	return connect.NewError(code, errors.New(msg))
}

func TestStatuses(t *testing.T) {
	const (
		create = "POST /v1/organizations"
		get    = "GET /v1/organizations/0198-acme"
	)
	tests := []struct {
		name   string
		route  string
		err    error // what identity answers
		status int
		want   string // a piece of the response body
	}{
		{"created", create, nil, 201, `"slug":"acme"`},
		{"found", get, nil, 200, `"id":"0198-acme"`},
		{"invalid", create, coded(connect.CodeInvalidArgument, "bad slug"), 400, "bad slug"},
		{"not found", get, coded(connect.CodeNotFound, "no such org"), 404, "no such org"},
		{"taken", create, coded(connect.CodeAlreadyExists, "slug taken"), 409, "slug taken"},
		{"identity is down", get, coded(connect.CodeUnavailable, "dial 10.0.0.7"), 503, "Service Unavailable"},
		{"identity is slow", get, coded(connect.CodeDeadlineExceeded, "2s"), 504, "Gateway Timeout"},
		{"a bug", get, errors.New("nil pointer"), 500, "Internal Server Error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			method, path, _ := strings.Cut(tt.route, " ")
			req := httptest.NewRequest(method, path, strings.NewReader(`{"name":"Acme Inc","slug":"acme"}`))
			rec := httptest.NewRecorder()
			New(quiet, signer, &fakeOrgs{err: tt.err}, nil).Handler().ServeHTTP(rec, req)
			body := rec.Body.String()
			if rec.Code != tt.status || !strings.Contains(body, tt.want) {
				t.Fatalf("got %d %s, want %d with %s", rec.Code, body, tt.status, tt.want)
			}
			if strings.Contains(body, "10.0.0.7") || strings.Contains(body, "nil pointer") {
				t.Fatalf("the body says what went wrong inside: %s", body)
			}
		})
	}
}

// A body we don't accept never reaches identity, and the error carries the request's ID.
func TestBadBody(t *testing.T) {
	for _, body := range []string{``, `{"name":"Acme"`, `{"name":"Acme","plan":"free"}`, `{} {}`} {
		orgs := &fakeOrgs{}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/organizations", strings.NewReader(body))
		New(quiet, signer, orgs, nil).Handler().ServeHTTP(rec, req)
		var p problem
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusBadRequest || orgs.calls != 0 {
			t.Fatalf("body %q: got %d, and %d calls to identity", body, rec.Code, orgs.calls)
		}
		if id := rec.Header().Get("X-Request-Id"); id == "" || p.RequestID != id {
			t.Fatalf("body %q: request ID %q in the body, %q in the header", body, p.RequestID, id)
		}
	}
}

// A logger that says nothing, and the key these tests' gateway signs with.
var (
	quiet  = slog.New(slog.DiscardHandler)
	signer = authn.NewSigner(authn.NewKey())
)

// fakeMembers stands in for identity's members, and keeps the context of the last call.
type fakeMembers struct {
	ctx context.Context
}

func (f *fakeMembers) AddMember(
	ctx context.Context, _ *identityv1.AddMemberRequest,
) (*identityv1.AddMemberResponse, error) {
	f.ctx = ctx
	return &identityv1.AddMemberResponse{}, nil
}

func (f *fakeMembers) ListMembers(
	ctx context.Context, _ *identityv1.ListMembersRequest,
) (*identityv1.ListMembersResponse, error) {
	f.ctx = ctx
	return &identityv1.ListMembersResponse{}, nil
}

// The tenant in the token is the organization in the URL, and a body can't change it.
func TestIdentify(t *testing.T) {
	acme, globex := uuid.NewV7().String(), uuid.NewV7().String()
	members := &fakeMembers{}
	api := New(quiet, signer, &fakeOrgs{}, members).Handler()
	call := func(method, path, body string) int {
		members.ctx = nil
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec.Code
	}

	if status := call("GET", "/v1/organizations/"+acme+"/members", ""); status != http.StatusOK {
		t.Fatalf("got %d", status)
	}
	claims, err := authn.NewVerifier(signer.Keys()).Verify(t.Context(), authn.Token(members.ctx))
	if err != nil || claims.Tenant.String() != acme || claims.Subject != anonymous {
		t.Fatalf("identity was sent %+v (err: %v), want a token for %s", claims, err, acme)
	}

	smuggled := `{"email":"eve@globex.test","role":"owner","organization_id":"` + globex + `"}`
	status := call("POST", "/v1/organizations/"+acme+"/members", smuggled)
	if status != http.StatusBadRequest || members.ctx != nil {
		t.Fatalf("a tenant in the body: got %d, and identity was called: %v", status, members.ctx != nil)
	}
	status = call("GET", "/v1/organizations/acme/members", "")
	if status != http.StatusBadRequest || members.ctx != nil {
		t.Fatalf("an organization that isn't a UUID: got %d", status)
	}
}
