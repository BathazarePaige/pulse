package rpc

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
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
// says goes into the context: who's calling, and the tenant they work for. It's a
// gate: it runs before a message is read, for a unary call and for a stream.
func authenticate(log *slog.Logger, tokens *authn.Verifier) connect.RequestGateFunc {
	return func(
		ctx context.Context, spec connect.Spec, _ connect.Peer, h http.Header,
	) (context.Context, error) {
		// A public call asks for no token, and it gets no tenant either.
		method, _ := spec.Schema.(protoreflect.MethodDescriptor)
		if rule, _ := authz.RuleOf(method); rule.Public {
			return ctx, nil
		}
		token, ok := strings.CutPrefix(h.Get(headerAuthorization), bearerPrefix)
		if !ok {
			return nil, refuse(ctx, log, spec, errors.New("no token"))
		}
		claims, err := tokens.Verify(ctx, token)
		if err != nil {
			return nil, refuse(ctx, log, spec, err)
		}
		ctx = authn.WithToken(authn.With(ctx, claims), token)
		return tenant.With(ctx, claims.Tenant), nil
	}
}

// refuse logs why a call was turned away. The caller only hears that it was.
func refuse(ctx context.Context, log *slog.Logger, spec connect.Spec, why error) error {
	log.WarnContext(ctx, "rpc refused", "procedure", spec.Procedure,
		"why", why.Error(), "request_id", RequestID(ctx))
	if errors.Is(why, authn.ErrNoKeys) {
		return connect.NewError(connect.CodeUnavailable, errors.New("can't check tokens right now"))
	}
	return connect.NewError(connect.CodeUnauthenticated, errors.New("a valid internal token is required"))
}

// bearer sends the token in the context along with a call. On the gateway that's the
// token it just signed. On a service it's the caller's token, passed on as it came.
func bearer() connect.Interceptor {
	return outgoing(func(ctx context.Context, h http.Header) {
		if token := authn.Token(ctx); token != "" {
			h.Set(headerAuthorization, bearerPrefix+token)
		}
	})
}
