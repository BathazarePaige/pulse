package admin

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/dev-marker/pulse/gen/pulse/audit/v1/auditv1connect"
	"github.com/dev-marker/pulse/gen/pulse/billing/v1/billingv1connect"
	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
)

// Clients are the services admin asks, each through its staff calls.
type Clients struct {
	Identity     identityv1connect.StaffServiceClient
	Billing      billingv1connect.StaffServiceClient
	Audit        auditv1connect.StaffServiceClient
	Entitlements entitlementsv1connect.EntitlementServiceClient
	Flags        entitlementsv1connect.FlagServiceClient
	// Where each service is, by the name in its contract's package: inside an
	// access, staff make the customer's own calls, to whichever service owns them.
	Services map[string]string
}

// Server is admin's HTTP API, for staff only. In production it sits on a
// private network, behind the company's VPN or an identity-aware proxy, and
// never behind the public gateway. That's one lock: every route still wants
// a staff session, and every service still checks the token it's given.
type Server struct {
	store   *Store
	signer  *authn.Signer
	login   *Login
	clients Clients
	log     *slog.Logger
	now     func() time.Time
}

// NewServer returns admin's API.
func NewServer(store *Store, signer *authn.Signer, login *Login, clients Clients, log *slog.Logger) *Server {
	return &Server{store: store, signer: signer, login: login, clients: clients, log: log, now: time.Now}
}

// Handler is every route admin serves.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /login", s.login.start)
	mux.HandleFunc("GET /auth/callback", s.login.callback)
	mux.Handle("GET "+authn.JWKSPath, s.signer.Keys())
	mux.HandleFunc("GET /v1/me", s.staff(s.me))
	mux.HandleFunc("GET /v1/tenants", s.staff(s.find))
	mux.HandleFunc("GET /v1/tenants/{id}", s.staff(s.tenant))
	mux.HandleFunc("POST /v1/tenants/{id}/holds", s.staff(s.hold))
	mux.HandleFunc("POST /v1/tenants/{id}/holds/{kind}/lift", s.staff(s.lift))
	mux.HandleFunc("POST /v1/tenants/{id}/credits", s.staff(s.credit))
	mux.HandleFunc("POST /v1/tenants/{id}/plan", s.staff(s.plan))
	mux.HandleFunc("POST /v1/tenants/{id}/overrides", s.staff(s.override))
	mux.HandleFunc("POST /v1/tenants/{id}/access", s.staff(s.startAccess))
	mux.HandleFunc("POST /v1/access/{id}/call/{service}/{method}", s.staff(s.call))
	mux.HandleFunc("POST /v1/access/{id}/end", s.staff(s.endAccess))
	mux.HandleFunc("POST /v1/flags/{key}", s.staff(s.flag))
	mux.HandleFunc("GET /v1/trail", s.staff(s.trail))
	return mux
}

// staff lets a request through only with a staff session, and hands the
// route the member of staff it belongs to.
func (s *Server) staff(next func(http.ResponseWriter, *http.Request, Staff)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			refuse(w, http.StatusUnauthorized, "sign in at /login")
			return
		}
		who, err := s.store.Session(r.Context(), cookie.Value)
		if errors.Is(err, ErrNoSession) {
			refuse(w, http.StatusUnauthorized, "sign in at /login")
			return
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		next(w, r, who)
	}
}

// as is ctx with a token for a member of staff, signed by admin, good for a
// minute like every other: their role's permissions, and no tenant.
func (s *Server) as(ctx context.Context, who Staff) (context.Context, error) {
	return s.sign(ctx, authn.Claims{
		Subject: authn.StaffSubject + who.ID.String(), Name: who.Name, Permissions: who.Permissions,
	})
}

func (s *Server) sign(ctx context.Context, c authn.Claims) (context.Context, error) {
	token, err := s.signer.Sign(c)
	if err != nil {
		return ctx, err
	}
	return authn.WithToken(ctx, token), nil
}

// me is who's signed in, and what their role lets them do.
func (s *Server) me(w http.ResponseWriter, _ *http.Request, who Staff) {
	reply(w, http.StatusOK, who)
}

var page = template.Must(template.New("home").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Pulse admin</title>
<style>body{font:18px/1.5 system-ui,sans-serif;max-width:640px;margin:96px auto}
body{color:#e7e7ea;background:#141418}a{color:#7aa7ff}code{color:#a7f3d0}h1{font-size:28px}</style>
</head><body>
<h1>Pulse admin</h1>
{{if .Name}}<p>Signed in as <b>{{.Name}}</b>, {{.Email}}.</p>
<p>Role: <b>{{.Role}}</b>. It lets you: {{range .Permissions}}<code>{{.}}</code> {{end}}</p>
{{else}}<p>For Pulse's own staff only.</p>
<p><a href="/login">Sign in with Pulse's identity provider</a></p>{{end}}
</body></html>`))

// home is the one page admin has: who's signed in, or the way to sign in.
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	var who Staff
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		who, _ = s.store.Session(r.Context(), cookie.Value)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, who)
}

// fail answers with what a service said, in HTTP's words.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	status := map[connect.Code]int{
		connect.CodeInvalidArgument:    http.StatusBadRequest,
		connect.CodeNotFound:           http.StatusNotFound,
		connect.CodePermissionDenied:   http.StatusForbidden,
		connect.CodeFailedPrecondition: http.StatusConflict,
		connect.CodeUnauthenticated:    http.StatusUnauthorized,
		connect.CodeUnavailable:        http.StatusServiceUnavailable,
	}[connect.CodeOf(err)]
	if status == 0 {
		s.log.ErrorContext(r.Context(), "admin: failed", "path", r.URL.Path, "err", err)
		refuse(w, http.StatusBadGateway, "something went wrong")
		return
	}
	var ce *connect.Error
	msg := err.Error()
	if errors.As(err, &ce) {
		msg = ce.Message()
	}
	refuse(w, status, msg)
}

// refuse answers with an error, in a few words.
func refuse(w http.ResponseWriter, status int, why string) {
	reply(w, status, map[string]string{"error": why})
}

// reply writes v as JSON: a contract's message the way protojson writes it.
func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if msg, ok := v.(proto.Message); ok {
		b, _ := protojson.MarshalOptions{UseProtoNames: true}.Marshal(msg)
		_, _ = w.Write(append(b, '\n'))
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// read decodes a request's JSON body into v.
func read(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(v); err != nil {
		refuse(w, http.StatusBadRequest, "the body must be JSON: "+err.Error())
		return false
	}
	return true
}

// org reads the organization a route names.
func org(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		refuse(w, http.StatusBadRequest, "that's not an organization's ID")
		return id, false
	}
	return id, true
}
