package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHealth(t *testing.T) {
	up := func(context.Context) error { return nil }
	down := func(context.Context) error { return errors.New("connection refused") }
	tests := []struct {
		name   string
		check  Check
		path   string
		status int
		body   string
	}{
		{"alive", up, "/healthz", 200, `{"status":"ok"}`},
		{"ready", up, "/readyz", 200, `{"postgres":"ok"}`},
		{"alive while a check fails", down, "/healthz", 200, `{"status":"ok"}`},
		{"not ready while a check fails", down, "/readyz", 503, `{"postgres":"down"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := New(slog.New(slog.DiscardHandler))
			srv.AddCheck("postgres", tt.check)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if body := strings.TrimSpace(rec.Body.String()); rec.Code != tt.status || body != tt.body {
				t.Fatalf("got %d %s, want %d %s", rec.Code, body, tt.status, tt.body)
			}
		})
	}
}

// TestRunStops starts a real server on a free port, cancels its context, and expects a clean stop.
func TestRunStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- New(slog.New(slog.DiscardHandler)).Run(ctx, "localhost:0", time.Second) }()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run returned %v, want a clean stop", err)
	}
}

// With two places, a third request at the same time is refused at once,
// and a place is free again as soon as a request is done. Health checks
// are never refused.
func TestLimit(t *testing.T) {
	srv := New(slog.New(slog.DiscardHandler), Limit(2))
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	srv.Handle("GET /slow", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
	}))
	srv.Handle("GET /quick", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	get := func(path string) int {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code
	}
	for range 2 {
		go get("/slow")
		<-started
	}
	if code := get("/quick"); code != http.StatusServiceUnavailable {
		t.Fatalf("a third request got %d, want 503", code)
	}
	if code := get("/healthz"); code != http.StatusOK {
		t.Fatalf("the health check got %d while full, want 200", code)
	}
	release <- struct{}{}
	for i := 0; get("/quick") != http.StatusOK; i++ {
		if i == 100 {
			t.Fatal("no place came free after a request was done")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
}

// Profiles are served only when an address is set for them, and never on
// the service's own port.
func TestDebug(t *testing.T) {
	srv := New(slog.New(slog.DiscardHandler))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("the public port answered %d for the profiles, want 404", rec.Code)
	}
	if srv.debug != "" {
		t.Fatalf("profiles are on at %q without being asked for", srv.debug)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv = New(slog.New(slog.DiscardHandler), Debug("127.0.0.1:6099"))
	go srv.Run(ctx, "127.0.0.1:0", time.Second)
	for i := 0; ; i++ {
		res, err := http.Get("http://127.0.0.1:6099/debug/pprof/")
		if err == nil && res.StatusCode == http.StatusOK {
			res.Body.Close()
			break
		}
		if i == 100 {
			t.Fatalf("no profiles on their own address: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
