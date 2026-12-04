package rpc

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/gen/pulse/identity/v1/identityv1connect"
)

// stub is an OrganizationService whose GetOrganization does whatever the test says.
type stub struct {
	identityv1connect.UnimplementedOrganizationServiceHandler
	get func(ctx context.Context) error
}

func (s stub) GetOrganization(
	ctx context.Context, _ *identityv1.GetOrganizationRequest,
) (*identityv1.GetOrganizationResponse, error) {
	return &identityv1.GetOrganizationResponse{}, s.get(ctx)
}

// serve runs get behind our handler options, on a real server that speaks h2c.
// It returns the server's address, and everything the handler logs.
func serve(t *testing.T, get func(ctx context.Context) error) (string, *bytes.Buffer) {
	return serveMux(t, func(mux *http.ServeMux, opts connect.HandlerOption) {
		mux.Handle(identityv1connect.NewOrganizationServiceHandler(stub{get: get}, opts))
	})
}

// serveMux does the same for any handlers: mount gets the mux, and our options.
func serveMux(t *testing.T, mount func(*http.ServeMux, connect.HandlerOption)) (string, *bytes.Buffer) {
	logs := new(bytes.Buffer)
	log := slog.New(slog.NewJSONHandler(logs, nil))
	mux := http.NewServeMux()
	mount(mux, HandlerOptions(log, tokens))
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.URL, logs
}

var quiet = slog.New(slog.DiscardHandler)

func TestRequestID(t *testing.T) {
	var got string
	var hasDeadline bool
	url, logs := serve(t, func(ctx context.Context) error {
		got = RequestID(ctx)
		_, hasDeadline = ctx.Deadline()
		return nil
	})
	client := NewClient(identityv1connect.NewOrganizationServiceClient, url, quiet)
	ctx := WithRequestID(signed(t), "from-the-gateway")
	if _, err := client.GetOrganization(ctx, &identityv1.GetOrganizationRequest{}); err != nil {
		t.Fatal(err)
	}
	if got != "from-the-gateway" || !strings.Contains(logs.String(), `"request_id":"from-the-gateway"`) {
		t.Fatalf("the handler saw request ID %q, and logged %s", got, logs)
	}
	if !hasDeadline {
		t.Fatal("the caller's deadline didn't reach the handler")
	}
	if _, err := client.GetOrganization(signed(t), &identityv1.GetOrganizationRequest{}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 26 {
		t.Fatalf("a call without an ID should get a new one, got %q", got)
	}
}

// Where a request came from travels with it, from the gateway to the service
// it calls, and on from there. A call that no request started has nothing.
func TestOriginTravels(t *testing.T) {
	var got Origin
	url, _ := serve(t, func(ctx context.Context) error {
		got = OriginOf(ctx)
		return nil
	})
	client := NewClient(identityv1connect.NewOrganizationServiceClient, url, quiet)
	from := Origin{Address: "127.0.0.1", Client: "curl/8.17.0"}
	ctx := WithOrigin(signed(t), from)
	if _, err := client.GetOrganization(ctx, &identityv1.GetOrganizationRequest{}); err != nil {
		t.Fatal(err)
	}
	if got != from {
		t.Fatalf("the handler saw %+v, want %+v", got, from)
	}
	if _, err := client.GetOrganization(signed(t), &identityv1.GetOrganizationRequest{}); err != nil {
		t.Fatal(err)
	}
	if got != (Origin{}) {
		t.Fatalf("a call from no request came from %+v", got)
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name    string
		get     func(ctx context.Context) error
		code    connect.Code
		message string
		logged  string
	}{
		{"a coded error passes through",
			func(context.Context) error { return connect.NewError(connect.CodeNotFound, errors.New("no org")) },
			connect.CodeNotFound, "no org", `"code":"not_found"`},
		{"a plain error becomes internal",
			func(context.Context) error { return errors.New("pq: password authentication failed") },
			connect.CodeInternal, "internal error", "password authentication failed"},
		{"a handler out of time says so",
			func(context.Context) error { return context.DeadlineExceeded },
			connect.CodeDeadlineExceeded, "context deadline exceeded", `"code":"deadline_exceeded"`},
		{"a panic becomes internal",
			func(context.Context) error { panic("nil map") },
			connect.CodeInternal, "internal error", `"panic":"nil map"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url, logs := serve(t, tt.get)
			client := NewClient(identityv1connect.NewOrganizationServiceClient, url, quiet)
			_, err := client.GetOrganization(signed(t), &identityv1.GetOrganizationRequest{})
			var cerr *connect.Error
			if !errors.As(err, &cerr) || cerr.Code() != tt.code || cerr.Message() != tt.message {
				t.Fatalf("got %v, want %s: %s", err, tt.code, tt.message)
			}
			if !strings.Contains(logs.String(), tt.logged) {
				t.Fatalf("the log should have %s, got %s", tt.logged, logs)
			}
		})
	}
}

// A handler that never answers: the client gives up at its deadline, and doesn't hang.
func TestDeadline(t *testing.T) {
	url, _ := serve(t, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	client := identityv1connect.NewOrganizationServiceClient(httpClient, url,
		connect.WithInterceptors(bearer(), deadline(50*time.Millisecond)))
	start := time.Now()
	_, err := client.GetOrganization(signed(t), &identityv1.GetOrganizationRequest{})
	if connect.CodeOf(err) != connect.CodeDeadlineExceeded || time.Since(start) > time.Second {
		t.Fatalf("got %v after %s, want deadline_exceeded after 50ms", err, time.Since(start))
	}
}

// A request's deadline goes with its calls: the server on the other side
// sees what its caller had left, and not two seconds of its own.
func TestDeadlineCarried(t *testing.T) {
	var left time.Duration
	url, _ := serve(t, func(ctx context.Context) error {
		end, _ := ctx.Deadline()
		left = time.Until(end)
		return nil
	})
	client := NewClient(identityv1connect.NewOrganizationServiceClient, url, quiet)
	ctx, cancel := context.WithTimeout(signed(t), 700*time.Millisecond)
	defer cancel()
	time.Sleep(200 * time.Millisecond) // the request spent some of it already
	if _, err := client.GetOrganization(ctx, &identityv1.GetOrganizationRequest{}); err != nil {
		t.Fatal(err)
	}
	if left > 500*time.Millisecond || left < 300*time.Millisecond {
		t.Fatalf("the handler had %v left, want what the caller had: about 500ms", left)
	}
	// A call with no deadline at all, like a background job's, gets the default.
	if _, err := client.GetOrganization(signed(t), &identityv1.GetOrganizationRequest{}); err != nil {
		t.Fatal(err)
	}
	if left > DefaultTimeout || left < DefaultTimeout-time.Second {
		t.Fatalf("the handler had %v left, want about %v", left, DefaultTimeout)
	}
}

// A call with too little time left isn't made: the server never hears of it.
func TestDeadlineTooLate(t *testing.T) {
	called := false
	url, _ := serve(t, func(ctx context.Context) error {
		called = true
		return nil
	})
	client := NewClient(identityv1connect.NewOrganizationServiceClient, url, quiet)
	ctx, cancel := context.WithTimeout(signed(t), MinLeft/2)
	defer cancel()
	_, err := client.GetOrganization(ctx, &identityv1.GetOrganizationRequest{})
	if connect.CodeOf(err) != connect.CodeDeadlineExceeded || called {
		t.Fatalf("got %v, and the server was called: %v; want deadline_exceeded, and no call", err, called)
	}
}
