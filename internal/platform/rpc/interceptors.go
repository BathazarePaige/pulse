package rpc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"connectrpc.com/connect"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// requestID makes sure a call a handler serves has an ID. It comes from the
// caller's header, else it's new. Where the request came from travels with it.
func requestID(ctx context.Context, _ connect.Spec, _ connect.Peer, h http.Header) (context.Context, error) {
	id := cmp.Or(h.Get(HeaderRequestID), NewRequestID())
	h.Set(HeaderRequestID, id)
	ctx = WithOrigin(ctx, Origin{Address: h.Get(HeaderAddress), Client: h.Get(HeaderClient)})
	return WithRequestID(ctx, id), nil
}

// passRequestID sends the context's request ID along with every call a client
// makes, unary or a stream. A call that has none gets a new one. Where the
// request came from goes along too.
func passRequestID() connect.Interceptor {
	return outgoing(func(ctx context.Context, _ connect.Spec, h http.Header) {
		h.Set(HeaderRequestID, cmp.Or(RequestID(ctx), h.Get(HeaderRequestID), NewRequestID()))
		if o := OriginOf(ctx); o.Address != "" {
			h.Set(HeaderAddress, o.Address)
			h.Set(HeaderClient, o.Client)
		}
	})
}

// outgoing sets headers on every call a client makes: a unary call, and a
// stream before it opens. On a handler it does nothing.
type outgoing func(ctx context.Context, spec connect.Spec, h http.Header)

func (o outgoing) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if req.Spec().IsClient {
			o(ctx, req.Spec(), req.Header())
		}
		return next(ctx, req)
	}
}

func (o outgoing) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := next(ctx, spec)
		o(ctx, spec, conn.RequestHeader())
		return conn
	}
}

func (o outgoing) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

// logging writes one line for every call a handler serves, unary or a stream,
// and for every unary call a client makes that fails: the procedure, the code
// and how long it took. A stream's line comes when it ends.
type logging struct {
	log *slog.Logger
}

func (l logging) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		start := time.Now()
		res, err := next(ctx, req)
		return res, l.done(ctx, req.Spec(), start, err)
	}
}

func (l logging) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		start := time.Now()
		return l.done(ctx, conn.Spec(), start, next(ctx, conn))
	}
}

// A client's stream fails where it's read: its caller logs what matters.
func (l logging) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// done logs how a call ended, and returns the error its caller should see.
func (l logging) done(ctx context.Context, spec connect.Spec, start time.Time, err error) error {
	code, failed := classify(err)
	attrs := []any{
		"procedure", spec.Procedure,
		"code", code,
		"ms", time.Since(start).Milliseconds(),
		"request_id", RequestID(ctx),
	}
	if who, ok := authn.From(ctx); ok {
		attrs = append(attrs, "subject", who.Subject)
	}
	span := trace.SpanFromContext(ctx)
	span.SetAttributes(attribute.String("pulse.request_id", RequestID(ctx)))
	if id, ok := tenant.From(ctx); ok {
		attrs = append(attrs, "tenant", id)
		span.SetAttributes(attribute.Stringer("pulse.tenant", id))
	}
	server := !spec.IsClient
	switch {
	case failed:
		l.log.ErrorContext(ctx, "rpc failed", append(attrs, "err", err.Error())...)
	case server:
		l.log.InfoContext(ctx, "rpc", attrs...)
	}
	if server && code == connect.CodeInternal.String() {
		err = internal()
	}
	// A handler that ran out of time says so with its code, like a client does.
	if server && errors.Is(err, context.DeadlineExceeded) {
		err = connect.NewError(connect.CodeDeadlineExceeded, err)
	}
	return err
}

// classify names how a call ended, and says whether our side failed: a bug, a
// dependency that's down, a deadline. An error with no code counts as internal.
func classify(err error) (code string, failed bool) {
	switch c := connect.CodeOf(err); {
	case err == nil:
		return "ok", false
	case errors.Is(err, context.Canceled):
		return connect.CodeCanceled.String(), false
	case errors.Is(err, context.DeadlineExceeded):
		return connect.CodeDeadlineExceeded.String(), true
	case c == connect.CodeUnknown, c == connect.CodeInternal:
		return connect.CodeInternal.String(), true
	case c == connect.CodeUnavailable, c == connect.CodeDeadlineExceeded:
		return c.String(), true
	default:
		return c.String(), false
	}
}

// internal is all a caller hears about a failure that's ours. The details stay in our log.
func internal() error {
	return connect.NewError(connect.CodeInternal, errors.New("internal error"))
}

// recovered turns a panic in a handler into an internal error, and logs the stack.
// Connect runs it around unary calls and streams alike.
func recovered(log *slog.Logger) connect.HandlerOption {
	return connect.WithRecover(func(ctx context.Context, spec connect.Spec, _ http.Header, p any) error {
		log.ErrorContext(ctx, "panic", "procedure", spec.Procedure, "panic", fmt.Sprint(p),
			"stack", string(debug.Stack()), "request_id", RequestID(ctx))
		return internal()
	})
}

// lifetime ends a stream when the token it was opened with expires. A stream
// can't outlive the proof of who's on the other end: the caller opens a new
// one, with a new token, and is checked again.
type lifetime struct{}

func (lifetime) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		if who, ok := authn.From(ctx); ok && !who.Expires.IsZero() {
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadline(ctx, who.Expires)
			defer cancel()
		}
		return next(ctx, conn)
	}
}

func (lifetime) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc { return next }

func (lifetime) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// MinLeft is the least time worth starting a call with. With less, the
// server on the other side would start work that nobody waits for.
const MinLeft = 20 * time.Millisecond

// errLate is a call we didn't make, because its time was nearly up.
var errLate = errors.New("not started: too little time left")

// deadline keeps a unary call inside its request's time. A call made for a
// request has what's left of the request's deadline, and no more: Connect
// sends it along, and the server works to it. A call with no deadline, like a
// background job's, gets d. A stream gets none: it ends when its token does.
func deadline(d time.Duration) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			end, ok := ctx.Deadline()
			if !ok {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, d)
				defer cancel()
			} else if time.Until(end) < MinLeft {
				return nil, connect.NewError(connect.CodeDeadlineExceeded, errLate)
			}
			return next(ctx, req)
		}
	}
}
