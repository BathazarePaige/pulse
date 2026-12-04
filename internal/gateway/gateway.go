// Package gateway is Pulse's only public door: REST and JSON on the outside,
// ConnectRPC to the services on the inside.
package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	"github.com/dev-marker/pulse/api"
	"github.com/dev-marker/pulse/gen/pulse/analytics/v1/analyticsv1connect"
	"github.com/dev-marker/pulse/gen/pulse/audit/v1/auditv1connect"
	"github.com/dev-marker/pulse/gen/pulse/billing/v1/billingv1connect"
	"github.com/dev-marker/pulse/gen/pulse/entitlements/v1/entitlementsv1connect"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
	"github.com/dev-marker/pulse/gen/pulse/metering/v1/meteringv1connect"
	"github.com/dev-marker/pulse/gen/pulse/monitor/v1/monitorv1connect"
	"github.com/dev-marker/pulse/gen/pulse/notify/v1/notifyv1connect"
	"github.com/dev-marker/pulse/gen/pulse/webhooks/v1/webhooksv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/ratelimit"
)

// API holds the public routes, and the clients they call.
type API struct {
	log      *slog.Logger
	tokens   *authn.Signer
	auth     identityv1connect.AuthServiceClient
	members  identityv1connect.MemberServiceClient
	roles    identityv1connect.RoleServiceClient
	sso      identityv1connect.SSOServiceClient
	keys     identityv1connect.APIKeyServiceClient
	monitors monitorv1connect.MonitorServiceClient
	billing  billingv1connect.BillingServiceClient
	plans    entitlementsv1connect.EntitlementServiceClient
	usage    meteringv1connect.MeteringServiceClient
	// who hears what, their inbox, and how they want to hear it
	notifications notifyv1connect.NotificationServiceClient
	// where the organization's own systems are told what happens, and what they were sent
	webhooks webhooksv1connect.WebhookServiceClient
	// where each organization is in its life, and the person's other organizations
	life   identityv1connect.LifecycleServiceClient
	audit  auditv1connect.AuditServiceClient // who did what, for the organization to read
	secure bool                              // cookies are for HTTPS only: everywhere but on a laptop
	// what an organization's checks add up to
	reports analyticsv1connect.AnalyticsServiceClient
	// customers' copies of their data: who asks for one, the files, and the key that signs their links
	exports identityv1connect.ExportServiceClient
	files   files.Store
	linkKey []byte
	// every caller's buckets, and what each organization's plan allows
	limits  ratelimit.Limiter
	allowed *entitled.Client
	proxies []netip.Prefix // the load balancers in front of us
	warned  atomic.Int64   // when we last said the limits are off
	told    sync.Map       // an API key, and until when we told it to wait
	known   *known         // the API keys identity told us about lately
	routes  *http.ServeMux // every route, to know a request's before it's served
	timeout time.Duration  // how long a request may take, from the door to its answer
}

// Clients is every service the gateway calls. A test fills in the ones it needs.
type Clients struct {
	Auth          identityv1connect.AuthServiceClient
	Members       identityv1connect.MemberServiceClient
	Roles         identityv1connect.RoleServiceClient
	SSO           identityv1connect.SSOServiceClient
	Keys          identityv1connect.APIKeyServiceClient // API keys: made by people, used by programs
	Monitors      monitorv1connect.MonitorServiceClient
	Billing       billingv1connect.BillingServiceClient
	Plans         entitlementsv1connect.EntitlementServiceClient
	Usage         meteringv1connect.MeteringServiceClient
	Notifications notifyv1connect.NotificationServiceClient
	Webhooks      webhooksv1connect.WebhookServiceClient
	Lifecycle     identityv1connect.LifecycleServiceClient
	Audit         auditv1connect.AuditServiceClient     // every organization's trail
	Exports       identityv1connect.ExportServiceClient // customers' copies of their data
	Files         files.Store                           // where those copies are
	LinkKey       []byte                                // what signs the links to them
	Limits        ratelimit.Limiter                     // every caller's bucket: none, and nobody is limited
	Allowed       *entitled.Client                      // what each organization's plan allows
	// reports on every organization's checks
	Reports analyticsv1connect.AnalyticsServiceClient
}

// New returns the API. It signs internal tokens with tokens, and calls the
// services in c. A client a test leaves out is nil.
func New(log *slog.Logger, tokens *authn.Signer, c Clients, secure bool) *API {
	return &API{
		log: log, tokens: tokens, auth: c.Auth, members: c.Members, roles: c.Roles, sso: c.SSO,
		keys: c.Keys, monitors: c.Monitors, billing: c.Billing, plans: c.Plans, usage: c.Usage,
		notifications: c.Notifications, webhooks: c.Webhooks, life: c.Lifecycle, audit: c.Audit,
		exports: c.Exports, files: c.Files, linkKey: c.LinkKey, secure: secure,
		limits: c.Limits, allowed: c.Allowed, reports: c.Reports,
		known: newKnown(10 * time.Second), timeout: 2 * time.Second,
	}
}

// Handler returns every public route, behind the request ID and the log line.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/signup", a.strangers(a.anonymous(a.signUp)))
	mux.HandleFunc("POST /v1/login", a.strangers(a.anonymous(a.logIn)))
	mux.HandleFunc("POST /v1/login/code", a.strangers(a.anonymous(a.finishLogIn)))
	mux.HandleFunc("POST /v1/login/choose", a.strangers(a.anonymous(a.chooseOrganization)))
	mux.HandleFunc("POST /v1/logout", a.anonymous(a.logOut))
	mux.HandleFunc("GET /v1/verify-email", a.strangers(a.anonymous(a.verifyEmail)))
	mux.HandleFunc("POST /v1/password-reset", a.strangers(a.anonymous(a.requestReset)))
	mux.HandleFunc("POST /v1/password-reset/confirm", a.strangers(a.anonymous(a.resetPassword)))
	mux.HandleFunc("GET /v1/me", a.identify(a.me))
	mux.HandleFunc("GET /v1/organization", a.identify(a.organization))
	mux.HandleFunc("POST /v1/organization/close", a.identify(a.closeOrganization))
	mux.HandleFunc("POST /v1/organization/reopen", a.identify(a.reopenOrganization))
	mux.HandleFunc("GET /v1/organizations", a.identify(a.myOrganizations))
	mux.HandleFunc("POST /v1/switch", a.identify(a.switchOrganization))
	mux.HandleFunc("GET /v1/members", a.identify(a.listMembers))
	mux.HandleFunc("PUT /v1/members/{id}/role", a.identify(a.changeRole))
	mux.HandleFunc("DELETE /v1/members/{id}", a.identify(a.removeMember))
	mux.HandleFunc("GET /v1/invitations", a.identify(a.listInvitations))
	mux.HandleFunc("POST /v1/invitations", a.verified(a.invite))
	mux.HandleFunc("DELETE /v1/invitations/{id}", a.identify(a.revokeInvitation))
	mux.HandleFunc("POST /v1/invitations/accept", a.strangers(a.optional(a.acceptInvitation)))
	mux.HandleFunc("GET /v1/roles", a.identify(a.listRoles))
	mux.HandleFunc("POST /v1/roles", a.identify(a.createRole))
	mux.HandleFunc("PUT /v1/roles/{id}", a.identify(a.updateRole))
	mux.HandleFunc("DELETE /v1/roles/{id}", a.identify(a.deleteRole))
	mux.HandleFunc("POST /v1/two-factor", a.identify(a.enrollTOTP))
	mux.HandleFunc("POST /v1/two-factor/confirm", a.identify(a.confirmTOTP))
	mux.HandleFunc("GET /v1/sso", a.identify(a.getSSO))
	mux.HandleFunc("PUT /v1/sso", a.identify(a.setSSO))
	mux.HandleFunc("DELETE /v1/sso", a.identify(a.removeSSO))
	mux.HandleFunc("GET /v1/sso/{slug}/login", a.loginSSO)
	mux.HandleFunc("GET /v1/sso/{slug}/start", a.anonymous(a.startSSO))
	mux.HandleFunc("GET /v1/sso/callback", a.anonymous(a.finishSSO))
	mux.HandleFunc("GET /v1/sso/done", a.identify(a.signedIn))
	mux.HandleFunc("GET /v1/plans", a.anonymous(a.listPlans))
	mux.HandleFunc("GET /v1/subscription", a.identify(a.getSubscription))
	mux.HandleFunc("POST /v1/subscription/start", a.identify(a.startSubscription))
	mux.HandleFunc("POST /v1/subscription/preview", a.identify(a.previewChange))
	mux.HandleFunc("PUT /v1/subscription/price", a.identify(a.changePrice))
	mux.HandleFunc("POST /v1/subscription/cancel", a.identify(a.cancelSubscription))
	mux.HandleFunc("DELETE /v1/subscription/cancel", a.identify(a.undoCancel))
	mux.HandleFunc("PUT /v1/payment-method", a.identify(a.attachPaymentMethod))
	mux.HandleFunc("GET /v1/invoices", a.identify(a.listInvoices))
	mux.HandleFunc("GET /v1/invoices/{id}", a.identify(a.getInvoice))
	mux.HandleFunc("GET /v1/entitlements", a.identify(a.getEntitlements))
	mux.HandleFunc("GET /v1/usage", a.identify(a.getUsage))
	mux.HandleFunc("GET /v1/quota", a.identify(a.getQuota))
	mux.HandleFunc("GET /v1/inbox", a.identify(a.listInbox))
	mux.HandleFunc("POST /v1/inbox/read", a.identify(a.markRead))
	mux.HandleFunc("GET /v1/inbox/stream", a.identify(a.watchInbox))
	mux.HandleFunc("GET /v1/preferences", a.identify(a.getPreferences))
	mux.HandleFunc("PUT /v1/preferences", a.identify(a.setPreference))
	mux.HandleFunc("POST /v1/webhooks/payfake", a.anonymous(a.paymentEvent))
	mux.HandleFunc("GET /v1/webhook-endpoints", a.identify(a.listEndpoints))
	mux.HandleFunc("POST /v1/webhook-endpoints", a.identify(a.createEndpoint))
	mux.HandleFunc("GET /v1/webhook-endpoints/{id}", a.identify(a.getEndpoint))
	mux.HandleFunc("PUT /v1/webhook-endpoints/{id}", a.identify(a.updateEndpoint))
	mux.HandleFunc("DELETE /v1/webhook-endpoints/{id}", a.identify(a.deleteEndpoint))
	mux.HandleFunc("POST /v1/webhook-endpoints/{id}/enable", a.identify(a.enableEndpoint))
	mux.HandleFunc("GET /v1/webhook-endpoints/{id}/secret", a.identify(a.getSecret))
	mux.HandleFunc("POST /v1/webhook-endpoints/{id}/secret/rotate", a.identify(a.rotateSecret))
	mux.HandleFunc("POST /v1/webhook-endpoints/{id}/test", a.identify(a.sendTest))
	mux.HandleFunc("GET /v1/webhook-endpoints/{id}/messages", a.identify(a.listMessages))
	mux.HandleFunc("GET /v1/webhook-endpoints/{id}/messages/{message}", a.identify(a.listAttempts))
	mux.HandleFunc("POST /v1/webhook-endpoints/{id}/messages/{message}/resend", a.identify(a.resend))
	mux.HandleFunc("POST /v1/webhook-endpoints/{id}/recover", a.identify(a.recoverSince))
	mux.HandleFunc("GET /v1/api-keys", a.identify(a.listKeys))
	mux.HandleFunc("POST /v1/api-keys", a.identify(a.createKey))
	mux.HandleFunc("POST /v1/api-keys/{id}/rotate", a.identify(a.rotateKey))
	mux.HandleFunc("DELETE /v1/api-keys/{id}", a.identify(a.revokeKey))
	mux.HandleFunc("GET /v1/audit/verify", a.identify(a.verifyTrail))
	mux.HandleFunc("GET /v1/audit/keys", a.anonymous(a.auditKeys))
	mux.HandleFunc("POST /v1/exports", a.identify(a.requestExport))
	mux.HandleFunc("GET /v1/exports", a.identify(a.listExports))
	mux.HandleFunc("GET /v1/exports/{id}", a.identify(a.getExport))
	mux.HandleFunc("GET /v1/exports/{id}/download", a.signedLink(a.identify(a.download)))
	mux.HandleFunc("GET /v1/reports/{id}/download", a.signedLink(a.identify(a.weekCSV)))
	mux.HandleFunc("GET /v1/openapi.yaml", a.contract)
	mux.Handle("GET /v1/reference/", docs())

	// The public contract: one implementation of each operation, reached with
	// a key or a session, checked against the document before it runs.
	doc := loadContract()
	strict := api.NewStrictHandlerWithOptions(a, nil, api.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: a.badRequest, ResponseErrorHandlerFunc: a.fail,
	})
	api.HandlerWithOptions(strict, api.StdHTTPServerOptions{
		BaseRouter:       mux,
		Middlewares:      []api.MiddlewareFunc{checked(doc), a.caller, deprecations(doc)},
		ErrorHandlerFunc: a.badRequest,
	})

	// A request that changes something, and comes from another site, stops here.
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := errors.New("this request came from another site")
		a.fail(w, r, connect.NewError(connect.CodePermissionDenied, err))
	}))
	a.routes = mux
	return a.observe(csrf.Handler(routed(mux)))
}

// badRequest is a request the contract's own code couldn't read: a parameter
// of the wrong type, or a body that isn't JSON.
func (a *API) badRequest(w http.ResponseWriter, r *http.Request, err error) {
	answer(w, r, invalidRequest, err.Error(), nil)
}

// decode reads one JSON object of at most a megabyte, and refuses fields it doesn't know.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid body: %w", err)
	}
	if dec.More() {
		return errors.New("invalid body: one JSON object, and nothing after it")
	}
	return nil
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
