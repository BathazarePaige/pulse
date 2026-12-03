package rpc

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// The internal token travels the way every bearer token does.
const (
	headerAuthorization = "Authorization"
	bearerPrefix        = "Bearer "
)

// authenticate lets a call through only with a valid internal token. What the token
// says goes into the context: who's calling, and the tenant they work for.
func authenticate(log *slog.Logger, tokens *authn.Verifier) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			// A public call asks for no token, and it gets no tenant either.
			method, _ := req.Spec().Schema.(protoreflect.MethodDescriptor)
			if rule, _ := authz.RuleOf(method); rule.Public {
				return next(ctx, req)
			}
			token, ok := strings.CutPrefix(req.Header().Get(headerAuthorization), bearerPrefix)
			if !ok {
				return nil, refuse(ctx, log, req, errors.New("no token"))
			}
			claims, err := tokens.Verify(ctx, token)
			if err != nil {
				return nil, refuse(ctx, log, req, err)
			}
			ctx = authn.WithToken(authn.With(ctx, claims), token)
			ctx = tenant.With(ctx, claims.Tenant)
			return next(ctx, req)
		}
	}
}

// refuse logs why a call was turned away. The caller only hears that it was.
func refuse(ctx context.Context, log *slog.Logger, req connect.AnyRequest, why error) error {
	log.WarnContext(ctx, "rpc refused", "procedure", req.Spec().Procedure,
		"why", why.Error(), "request_id", RequestID(ctx))
	if errors.Is(why, authn.ErrNoKeys) {
		return connect.NewError(connect.CodeUnavailable, errors.New("can't check tokens right now"))
	}
	return connect.NewError(connect.CodeUnauthenticated, errors.New("a valid internal token is required"))
}

// bearer sends the token in the context along with a call. On the gateway that's the
// token it just signed. On a service it's the caller's token, passed on as it came.
func bearer() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if token := authn.Token(ctx); token != "" {
				req.Header().Set(headerAuthorization, bearerPrefix+token)
			}
			return next(ctx, req)
		}
	}
}
