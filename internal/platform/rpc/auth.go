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

// HeaderCaller carries the calling service's own token, beside the person's.
const HeaderCaller = "Pulse-Caller"

// authenticate lets a call through only with a valid internal token. What the token
// says goes into the context: who's calling, and the tenant they work for. It's a
// gate: it runs before a message is read, for a unary call and for a stream.
func authenticate(log *slog.Logger, tokens *authn.Verifier) connect.RequestGateFunc {
	return func(
		ctx context.Context, spec connect.Spec, _ connect.Peer, h http.Header,
	) (context.Context, error) {
		// A public call asks for no token, and it gets no tenant either.
		method, _ := spec.Schema.(protoreflect.MethodDescriptor)
		rule, _ := authz.RuleOf(method)
		if rule.Public {
			return ctx, nil
		}
		if len(rule.Callers) > 0 {
			// A call only some of our services may make: the caller proves which one.
			token := h.Get(HeaderCaller)
			if token == "" {
				return nil, refuse(ctx, log, spec, errNoCaller)
			}
			caller, err := tokens.Caller(ctx, token, audience(spec.Procedure), rule.Callers)
			if err != nil {
				return nil, refuse(ctx, log, spec, err)
			}
			ctx = authn.WithCaller(ctx, caller)
			if h.Get(headerAuthorization) == "" {
				return ctx, nil // no person behind this call, and none is needed
			}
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

// errNoCaller is a call that only our services may make, from something that didn't say which.
var errNoCaller = errors.New("no service token")

// refuse logs why a call was turned away. The caller only hears that it was.
func refuse(ctx context.Context, log *slog.Logger, spec connect.Spec, why error) error {
	log.WarnContext(ctx, "rpc refused", "procedure", spec.Procedure,
		"why", why.Error(), "request_id", RequestID(ctx))
	if errors.Is(why, errNoCaller) {
		return connect.NewError(connect.CodeUnauthenticated,
			errors.New("only our own services may call this"))
	}
	if errors.Is(why, authn.ErrNotACaller) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("this service may not call this"))
	}
	if errors.Is(why, authn.ErrNoKeys) {
		return connect.NewError(connect.CodeUnavailable, errors.New("can't check tokens right now"))
	}
	return connect.NewError(connect.CodeUnauthenticated, errors.New("a valid internal token is required"))
}

// bearer sends the token in the context along with a call. On the gateway that's the
// token it just signed. On a service it's the caller's token, passed on as it came.
func bearer() connect.Interceptor {
	return outgoing(func(ctx context.Context, _ connect.Spec, h http.Header) {
		if token := authn.Token(ctx); token != "" {
			h.Set(headerAuthorization, bearerPrefix+token)
		}
	})
}

// introduce signs a token for every call, saying which of our services is calling,
// and for which service. The audience is the called service's package, so a token
// can't be replayed against another service.
func introduce(self *authn.Service) connect.Interceptor {
	return outgoing(func(_ context.Context, spec connect.Spec, h http.Header) {
		if token, err := self.Sign(audience(spec.Procedure)); err == nil {
			h.Set(HeaderCaller, token)
		}
	})
}

// audience is the service a procedure belongs to: notify, for
// /pulse.notify.v1.NotificationService/SendAccountEmail.
func audience(procedure string) string {
	pkg, _, _ := strings.Cut(strings.TrimPrefix(procedure, "/pulse."), ".")
	return pkg
}
