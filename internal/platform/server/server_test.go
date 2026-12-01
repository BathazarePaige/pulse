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
