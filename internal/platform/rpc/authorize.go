package rpc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
func authorize(log *slog.Logger) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			method, _ := req.Spec().Schema.(protoreflect.MethodDescriptor)
			rule, declared := authz.RuleOf(method)
			if !declared {
				// A contract that doesn't say is our bug, and nobody gets in through a bug.
				log.ErrorContext(ctx, "rpc has no rule", "procedure", req.Spec().Procedure)
				return nil, connect.NewError(connect.CodePermissionDenied, errNoRule)
			}
			who, _ := authn.From(ctx)
			if rule.Open || rule.Public || slices.Contains(who.Permissions, rule.Permission) {
				return next(ctx, req)
			}
			log.WarnContext(ctx, "rpc denied", "procedure", req.Spec().Procedure,
				"missing", rule.Permission, "subject", who.Subject, "tenant", who.Tenant,
				"request_id", RequestID(ctx))
			return nil, connect.NewError(connect.CodePermissionDenied,
				fmt.Errorf("this needs the permission %s", rule.Permission))
		}
	}
}
