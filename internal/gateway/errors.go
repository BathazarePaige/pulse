package gateway

import (
	"errors"
	"net/http"

	"connectrpc.com/connect"

	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/rpc"
)

// statuses is the one place a Connect code becomes an HTTP status.
// A code that isn't here is a 500.
var statuses = map[connect.Code]int{
	connect.CodeInvalidArgument:    http.StatusBadRequest,
	connect.CodeUnauthenticated:    http.StatusUnauthorized,
	connect.CodePermissionDenied:   http.StatusForbidden,
	connect.CodeNotFound:           http.StatusNotFound,
	connect.CodeAlreadyExists:      http.StatusConflict,
	connect.CodeFailedPrecondition: http.StatusConflict,
	connect.CodeResourceExhausted:  http.StatusTooManyRequests,
	connect.CodeUnavailable:        http.StatusServiceUnavailable,
	connect.CodeDeadlineExceeded:   http.StatusGatewayTimeout,
}

// problem is the JSON body of every error the gateway answers with.
type problem struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	Entitlement string `json:"entitlement,omitempty"` // what the plan doesn't allow
	Upgrade     string `json:"upgrade,omitempty"`     // and what would
	RequestID   string `json:"request_id"`
}

// fail answers with the status for err's code. Only what the caller got wrong is
// described. Our own failures get the status text and nothing else.
func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	// Past what the plan allows is a 402: paying for a bigger plan fixes it.
	if key, ok := entitled.Refused(err); ok {
		cerr := new(connect.Error)
		errors.As(err, &cerr)
		respond(w, http.StatusPaymentRequired, problem{
			Code: "plan_limit", Message: cerr.Message(), Entitlement: key,
			Upgrade: "a bigger plan allows this", RequestID: rpc.RequestID(r.Context()),
		})
		return
	}
	code := connect.CodeOf(err)
	status, ok := statuses[code]
	if !ok {
		code, status = connect.CodeInternal, http.StatusInternalServerError
	}
	msg := http.StatusText(status)
	if cerr := new(connect.Error); status < 500 && errors.As(err, &cerr) {
		msg = cerr.Message()
		// How long to wait, when a service said so.
		if wait := cerr.Meta().Get("Retry-After"); wait != "" {
			w.Header().Set("Retry-After", wait)
		}
	}
	respond(w, status, problem{Code: code.String(), Message: msg, RequestID: rpc.RequestID(r.Context())})
}
