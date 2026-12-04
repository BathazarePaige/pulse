package rpc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

// errNoRule is what a caller hears about an RPC we forgot to write a rule for.
var errNoRule = errors.New("this call isn't open to anybody yet")

// authorize is the one place in Pulse where a permission is checked. It reads the
// rule an RPC declares in its contract, and holds the caller's token against it.
func authorize(log *slog.Logger) connect.RequestGateFunc {
	return func(
		ctx context.Context, spec connect.Spec, _ connect.Peer, _ http.Header,
	) (context.Context, error) {
		method, _ := spec.Schema.(protoreflect.MethodDescriptor)
		rule, declared := authz.RuleOf(method)
		if !declared {
			// A contract that doesn't say is our bug, and nobody gets in through a bug.
			log.ErrorContext(ctx, "rpc has no rule", "procedure", spec.Procedure)
			return nil, connect.NewError(connect.CodePermissionDenied, errNoRule)
		}
		who, _ := authn.From(ctx)
		// A call between services was checked as it came in: only a caller it names got this far.
		if rule.Open || rule.Public || len(rule.Callers) > 0 ||
			slices.Contains(who.Permissions, rule.Permission) {
			return ctx, nil
		}
		log.WarnContext(ctx, "rpc denied", "procedure", spec.Procedure,
			"missing", rule.Permission, "subject", who.Subject, "tenant", who.Tenant,
			"request_id", RequestID(ctx))
		return nil, connect.NewError(connect.CodePermissionDenied,
			fmt.Errorf("this needs the permission %s", rule.Permission))
	}
}
