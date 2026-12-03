package gateway

import (
	"context"
	"strings"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/gen/pulse/monitor/v1/monitorv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

// fakeMonitors stands in for the monitor service. It answers every call with
// err, and keeps the context and the request of the last one.
type fakeMonitors struct {
	monitorv1connect.MonitorServiceClient // the calls these tests don't make
	err                                   error
	ctx                                   context.Context
	created                               *monitorv1.CreateMonitorRequest
}

func (f *fakeMonitors) CreateMonitor(
	ctx context.Context, req *monitorv1.CreateMonitorRequest,
) (*monitorv1.CreateMonitorResponse, error) {
	f.ctx, f.created = ctx, req
	return &monitorv1.CreateMonitorResponse{Monitor: &monitorv1.Monitor{
		Id: uuid.NewV7().String(), Name: req.GetName(), Url: req.GetUrl(), Status: "unknown",
		CreatedAt: timestamppb.Now(),
	}}, f.err
}

func (f *fakeMonitors) ListMonitors(
	ctx context.Context, _ *monitorv1.ListMonitorsRequest,
) (*monitorv1.ListMonitorsResponse, error) {
	f.ctx = ctx
	return &monitorv1.ListMonitorsResponse{}, f.err
}

func (f *fakeMonitors) RunCheck(
	ctx context.Context, _ *monitorv1.RunCheckRequest,
) (*monitorv1.RunCheckResponse, error) {
	f.ctx = ctx
	return &monitorv1.RunCheckResponse{Check: &monitorv1.Check{
		Up: true, StatusCode: 200, StartedAt: timestamppb.Now(),
		Connect: durationpb.New(1500 * time.Microsecond), Total: durationpb.New(42 * time.Millisecond),
	}}, f.err
}

// The monitor routes need a session, and the monitor service gets a token that
// carries the session's tenant. The body can't name another one.
func TestMonitorRoutes(t *testing.T) {
	session := ada(true)
	monitors := &fakeMonitors{}
	api := New(quiet, signer, &fakeAuth{session: session}, nil, nil, nil, monitors, nil, nil, nil,
		nil, nil, false).Handler()
	cookie := "pulse_session=adas-token"
	const body = `{"name":"Acme's shop","url":"https://shop.acme.test/health"}`

	if rec := call(api, "POST", "/v1/monitors", body); rec.Code != 401 || monitors.ctx != nil {
		t.Fatalf("without a session: got %d, and the service was called: %v", rec.Code, monitors.ctx != nil)
	}
	rec := call(api, "POST", "/v1/monitors", body, "Cookie", cookie)
	if rec.Code != 201 || monitors.created.GetUrl() != "https://shop.acme.test/health" ||
		!strings.Contains(rec.Body.String(), `"status":"unknown"`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	claims, err := authn.NewVerifier(signer.Keys()).Verify(t.Context(), authn.Token(monitors.ctx))
	if err != nil || claims.Tenant.String() != session.GetOrganizationId() ||
		claims.Subject != session.GetUserId() || !authz.Covers(claims.Permissions, session.GetPermissions()) {
		t.Fatalf("the token says %+v (%v), want Ada's session", claims, err)
	}
	stolen := `{"name":"x","url":"https://x.test","tenant_id":"` + uuid.NewV7().String() + `"}`
	if rec := call(api, "POST", "/v1/monitors", stolen, "Cookie", cookie); rec.Code != 400 {
		t.Fatalf("a body that names a tenant: got %d %s", rec.Code, rec.Body)
	}

	// What the service refuses comes back with its status, word for word.
	monitors.err = coded(connect.CodePermissionDenied, "this needs the permission monitors:write")
	rec = call(api, "POST", "/v1/monitors", body, "Cookie", cookie)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "monitors:write") {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	monitors.err = coded(connect.CodeNotFound, "no such monitor")
	if rec := call(api, "GET", "/v1/monitors", "", "Cookie", cookie); rec.Code != 404 {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

// A check by hand answers with what the visit found, and its durations are
// in milliseconds.
func TestRunCheck(t *testing.T) {
	monitors, auth := &fakeMonitors{}, &fakeAuth{session: ada(true)}
	api := New(quiet, signer, auth, nil, nil, nil, monitors, nil, nil, nil,
		nil, nil, false).Handler()
	path := "/v1/monitors/" + uuid.NewV7().String() + "/checks"

	rec := call(api, "POST", path, "", "Cookie", "pulse_session=adas-token")
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"connect":1.5`) ||
		!strings.Contains(rec.Body.String(), `"total":42`) {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}
