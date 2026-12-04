package admin

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/admin/migrations"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
)

// identity is the part of identity admin tells about accesses: what it heard.
type identity struct {
	identityv1connect.StaffServiceClient
	mu    sync.Mutex
	heard []string
}

func (i *identity) StartAccess(
	_ context.Context, req *identityv1.StartAccessRequest,
) (*identityv1.StartAccessResponse, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.heard = append(i.heard, "started: "+req.GetReason())
	return &identityv1.StartAccessResponse{}, nil
}

func (i *identity) EndAccess(
	_ context.Context, req *identityv1.EndAccessRequest,
) (*identityv1.EndAccessResponse, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.heard = append(i.heard, "ended: "+req.GetReason())
	return &identityv1.EndAccessResponse{}, nil
}

func (i *identity) said() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.heard)
}

// rig is admin on the real database, with identity faked and a monitor that
// keeps the token of the last call it got.
type rig struct {
	srv      *Server
	identity *identity
	token    chan string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	db := pgtest.Open(t, "admin", migrations.FS)
	r := &rig{identity: &identity{}, token: make(chan string, 1)}
	monitor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.token <- strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
		_, _ = io.WriteString(w, `{"monitors":[]}`)
	}))
	t.Cleanup(monitor.Close)
	clients := Clients{Identity: r.identity, Services: map[string]string{"monitor": monitor.URL}}
	signer := authn.NewStaffSigner(authn.NewKey())
	r.srv = NewServer(NewStore(db), signer, nil, clients, slog.New(slog.DiscardHandler))
	return r
}

// hire puts somebody on the staff with a role, signs them in, and returns
// their session's cookie.
func (r *rig) hire(t *testing.T, role string) (Staff, *http.Cookie) {
	t.Helper()
	email := role + "-" + uuid.NewV7().String() + "@pulse.test"
	const hire = "INSERT INTO staff (email, name, role) VALUES ($1, $2, $3)"
	if _, err := r.srv.store.db.Exec(t.Context(), hire, email, "Theo Brandt", role); err != nil {
		t.Fatal(err)
	}
	who, token, err := r.srv.store.SignIn(t.Context(), email)
	if err != nil {
		t.Fatal(err)
	}
	return who, &http.Cookie{Name: sessionCookie, Value: token}
}

func (r *rig) do(cookie *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.AddCookie(cookie)
	res := httptest.NewRecorder()
	r.srv.Handler().ServeHTTP(res, req)
	return res
}

// Working inside an account needs a reason and a time limit, reads unless
// the role may write, and is refused once its time is up. The customer's
// trail hears when it starts and when it ends.
func TestAccessHasAReasonATimeAndACeiling(t *testing.T) {
	r := newRig(t)
	theo, cookie := r.hire(t, authz.Support)
	path := "/v1/tenants/" + uuid.NewV7().String() + "/access"
	for body, want := range map[string]int{
		`{"reason": "ticket 4127", "minutes": 5, "write": true}`: http.StatusForbidden,
		`{"reason": "", "minutes": 5}`:                           http.StatusBadRequest,
		`{"reason": "ticket 4127", "minutes": 61}`:               http.StatusBadRequest,
	} {
		if res := r.do(cookie, "POST", path, body); res.Code != want {
			t.Fatalf("%s: got %d %s, want %d", body, res.Code, res.Body, want)
		}
	}
	res := r.do(cookie, "POST", path, `{"reason": "ticket 4127", "minutes": 1}`)
	if res.Code != http.StatusCreated || !slices.Equal(r.identity.said(), []string{"started: ticket 4127"}) {
		t.Fatalf("got %d %s, and identity heard %v", res.Code, res.Body, r.identity.said())
	}
	id := strings.Split(res.Body.String(), `"`)[3]

	call := "/v1/access/" + id + "/call/pulse.monitor.v1.MonitorService/ListMonitors"
	if res := r.do(cookie, "POST", call, "{}"); res.Code != http.StatusOK {
		t.Fatalf("got %d %s", res.Code, res.Body)
	}
	trust := authn.NewVerifier(authn.Keys{}).WithStaff(r.srv.signer.Keys())
	said, err := trust.Verify(t.Context(), <-r.token)
	org := strings.Split(path, "/")[3]
	if err != nil || !said.Staff || said.Acting != id || said.Name != theo.Name ||
		said.Tenant.String() != org || !slices.Equal(said.Permissions, authz.Acting) {
		t.Fatalf("the token said %+v, %v", said, err)
	}

	// A minute and a second later, the access is over, and the job says so.
	r.srv.now = func() time.Time { return time.Now().Add(61 * time.Second) }
	if res := r.do(cookie, "POST", call, "{}"); res.Code != http.StatusForbidden {
		t.Fatalf("after its time: got %d %s, want 403", res.Code, res.Body)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- r.srv.Ender(10 * time.Millisecond)(ctx) }()
	for range 100 {
		if len(r.identity.said()) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	<-done
	if heard := r.identity.said(); len(heard) != 2 || heard[1] != "ended: its time ran out" {
		t.Fatalf("identity heard %v", heard)
	}
}

// Only somebody on the staff signs in, and nobody who has left.
func TestOnlyStaffSignIn(t *testing.T) {
	r := newRig(t)
	if _, _, err := r.srv.store.SignIn(t.Context(), "ada@acme.test"); !errors.Is(err, ErrNotStaff) {
		t.Fatalf("a customer: got %v, want not staff", err)
	}
	who, cookie := r.hire(t, authz.Lead)
	const leave = "UPDATE staff SET left_at = now() WHERE id = $1"
	if _, err := r.srv.store.db.Exec(t.Context(), leave, who.ID); err != nil {
		t.Fatal(err)
	}
	if res := r.do(cookie, "GET", "/v1/me", ""); res.Code != http.StatusUnauthorized {
		t.Fatalf("somebody who left: got %d, want 401", res.Code)
	}
	if _, _, err := r.srv.store.SignIn(t.Context(), who.Email); !errors.Is(err, ErrNotStaff) {
		t.Fatalf("signing in again: got %v, want not staff", err)
	}
}
