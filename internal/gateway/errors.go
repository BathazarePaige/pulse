package gateway

import (
	"encoding/json"
	"errors"
	"net/http"

	"connectrpc.com/connect"

	"github.com/dev-marker/pulse/api"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/rpc"
)

// problems is where every kind of problem is explained. A type is a promise,
// like a route: a client tests for it, so it never changes.
const problems = "https://pulse.test/problems/"

// A kind of problem: its status, the name in its type, and its title.
type kind struct {
	status int
	name   string
	title  string
}

// Every kind of problem the gateway answers with.
var (
	invalidRequest   = kind{http.StatusBadRequest, "invalid-request", "Invalid request"}
	unauthenticated  = kind{http.StatusUnauthorized, "unauthenticated", "Not authenticated"}
	paymentRequired  = kind{http.StatusPaymentRequired, "payment-required", "Payment required"}
	notReady         = kind{http.StatusConflict, "not-ready", "Not ready yet"}
	accountClosed    = kind{http.StatusForbidden, "account-closed", "The account is closed"}
	planLimit        = kind{http.StatusPaymentRequired, "plan-limit", "Over the plan's limit"}
	forbidden        = kind{http.StatusForbidden, "forbidden", "Forbidden"}
	notFound         = kind{http.StatusNotFound, "not-found", "Not found"}
	methodNotAllowed = kind{http.StatusMethodNotAllowed, "method-not-allowed", "Method not allowed"}
	conflict         = kind{http.StatusConflict, "conflict", "Conflict"}
	gone             = kind{http.StatusGone, "gone", "Gone"}
	tooMany          = kind{http.StatusTooManyRequests, "too-many-requests", "Too many requests"}
	internal         = kind{http.StatusInternalServerError, "internal", "Internal error"}
	unavailable      = kind{http.StatusServiceUnavailable, "unavailable", "Unavailable"}
	timeout          = kind{http.StatusGatewayTimeout, "timeout", "Timed out"}
)

// kinds is the one place a Connect code becomes a kind of problem.
// A code that isn't here is an internal error.
var kinds = map[connect.Code]kind{
	connect.CodeInvalidArgument:    invalidRequest,
	connect.CodeUnauthenticated:    unauthenticated,
	connect.CodePermissionDenied:   forbidden,
	connect.CodeNotFound:           notFound,
	connect.CodeAlreadyExists:      conflict,
	connect.CodeFailedPrecondition: conflict,
	connect.CodeResourceExhausted:  tooMany,
	connect.CodeUnavailable:        unavailable,
	connect.CodeDeadlineExceeded:   timeout,
}

// fail answers with the problem for err. Only what the caller got wrong is
// described. Our own failures get their title, and nothing else.
func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	// Past what the plan allows: paying for a bigger plan fixes it.
	if key, ok := entitled.Refused(err); ok {
		cerr := new(connect.Error)
		errors.As(err, &cerr)
		answer(w, r, planLimit, cerr.Message(), func(p *api.Problem) {
			upgrade := "a bigger plan allows this"
			p.Entitlement, p.Upgrade = &key, &upgrade
		})
		return
	}
	k, ok := kinds[connect.CodeOf(err)]
	if !ok {
		k = internal
	}
	detail := ""
	if cerr := new(connect.Error); k.status < 500 && errors.As(err, &cerr) {
		detail = cerr.Message()
		// How long to wait, when a service said so.
		if wait := cerr.Meta().Get("Retry-After"); wait != "" {
			w.Header().Set("Retry-After", wait)
		}
	}
	answer(w, r, k, detail, nil)
}

// answer writes a problem document, RFC 9457: its kind, what went wrong this
// time, and where. more fills in what a kind has of its own.
func answer(w http.ResponseWriter, r *http.Request, k kind, detail string, more func(*api.Problem)) {
	p := api.Problem{Type: problems + k.name, Title: k.title, Status: k.status, Instance: &r.URL.Path}
	if detail != "" {
		p.Detail = &detail
	}
	if id := rpc.RequestID(r.Context()); id != "" {
		p.RequestId = &id
	}
	if more != nil {
		more(&p)
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(k.status)
	_ = json.NewEncoder(w).Encode(p)
}

// routed answers a path nobody registered, or a method a path doesn't take,
// with a problem too. The router decides which, and we write it our way.
func routed(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		quiet := &swallowed{header: http.Header{}}
		mux.ServeHTTP(quiet, r)
		switch quiet.status {
		case http.StatusMethodNotAllowed:
			w.Header().Set("Allow", quiet.header.Get("Allow"))
			answer(w, r, methodNotAllowed, r.Method+" isn't one of "+quiet.header.Get("Allow"), nil)
		case http.StatusNotFound:
			answer(w, r, notFound, "there's nothing at "+r.URL.Path, nil)
		default:
			mux.ServeHTTP(w, r)
		}
	})
}

// swallowed keeps the status and the headers the router chose, and drops its text.
type swallowed struct {
	header http.Header
	status int
}

func (s *swallowed) Header() http.Header         { return s.header }
func (s *swallowed) Write(b []byte) (int, error) { return len(b), nil }
func (s *swallowed) WriteHeader(status int)      { s.status = status }
