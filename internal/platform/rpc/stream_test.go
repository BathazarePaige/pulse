package rpc

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"

	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
	"github.com/dev-marker/pulse/gen/pulse/notify/v1/notifyv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// inbox is a NotificationService whose WatchInbox does whatever the test says.
type inbox struct {
	notifyv1connect.UnimplementedNotificationServiceHandler
	watch func(ctx context.Context, stream *connect.ServerStream[notifyv1.WatchInboxResponse]) error
}

func (s inbox) WatchInbox(
	ctx context.Context, _ *notifyv1.WatchInboxRequest,
	stream *connect.ServerStream[notifyv1.WatchInboxResponse],
) error {
	return s.watch(ctx, stream)
}

// A stream gets everything a unary call gets from the kit: a request ID, a
// checked token and its tenant, a log line, and a panic that's caught.
func TestStreamsGetTheKit(t *testing.T) {
	acme := uuid.NewV7()
	tests := []struct {
		name   string
		ctx    context.Context
		watch  func(context.Context, *connect.ServerStream[notifyv1.WatchInboxResponse]) error
		code   connect.Code // 0: it worked
		logged string
	}{
		{"no token", t.Context(), nil, connect.CodeUnauthenticated, `"why":"no token"`},
		{"a token for Acme", WithRequestID(signedBy(t, signer, acme), "from-the-gateway"),
			func(ctx context.Context, s *connect.ServerStream[notifyv1.WatchInboxResponse]) error {
				if id, _ := tenant.From(ctx); id != acme || RequestID(ctx) != "from-the-gateway" {
					return errors.New("the stream doesn't know who's calling")
				}
				return s.Send(&notifyv1.WatchInboxResponse{})
			}, 0, `"request_id":"from-the-gateway","subject":"ada","tenant":"` + acme.String()},
		{"a panic", signed(t),
			func(context.Context, *connect.ServerStream[notifyv1.WatchInboxResponse]) error {
				panic("nil map")
			},
			connect.CodeInternal, `"panic":"nil map"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, logs := serveMux(t, func(mux *http.ServeMux, opts connect.HandlerOption) {
				mux.Handle(notifyv1connect.NewNotificationServiceHandler(inbox{watch: tt.watch}, opts))
			})
			client := NewClient(notifyv1connect.NewNotificationServiceClient, url, quiet)
			stream, err := client.WatchInbox(tt.ctx, &notifyv1.WatchInboxRequest{})
			if err != nil {
				t.Fatal(err)
			}
			for stream.Receive() {
			}
			if err := stream.Err(); connect.CodeOf(err) != tt.code && (err != nil || tt.code != 0) {
				t.Fatalf("got %v, want %v", err, tt.code)
			}
			if !strings.Contains(logs.String(), tt.logged) {
				t.Fatalf("the log should have %s, got %s", tt.logged, logs)
			}
		})
	}
}

// A stream ends when the token it was opened with does.
func TestStreamEndsWithItsToken(t *testing.T) {
	ctx := authn.With(t.Context(), authn.Claims{Expires: time.Now().Add(100 * time.Millisecond)})
	start := time.Now()
	err := lifetime{}.WrapStreamingHandler(func(ctx context.Context, _ connect.StreamingHandlerConn) error {
		<-ctx.Done()
		return nil
	})(ctx, nil)
	if took := time.Since(start); err != nil || took < 100*time.Millisecond || took > time.Second {
		t.Fatalf("the stream ended after %v, %v, want when its token did", took, err)
	}
}
