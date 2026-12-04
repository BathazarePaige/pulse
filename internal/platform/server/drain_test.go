package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"
)

// A stopping server first says it isn't ready, and keeps answering for the delay,
// each answer closing its connection. Only then does it stop taking requests.
func TestDrain(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	srv := New(slog.New(slog.DiscardHandler), Drain(300*time.Millisecond))
	srv.Handle("GET /hello", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx, addr, time.Second) }()
	get := func(path string) (*http.Response, error) {
		res, err := http.Get("http://" + addr + path)
		if err == nil {
			res.Body.Close()
		}
		return res, err
	}
	for i := 0; ; i++ {
		if res, err := get("/readyz"); err == nil && res.StatusCode == http.StatusOK {
			break
		}
		if i == 100 {
			t.Fatal("the server never got ready")
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
	if res, err := get("/readyz"); err != nil || res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("stopping: readyz got %v %v, want 503", res, err)
	}
	if res, err := get("/hello"); err != nil || res.StatusCode != http.StatusOK || !res.Close {
		t.Fatalf("stopping: a request got %v %v, want 200 and the connection closed", res, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Run returned %v", err)
	}
	if _, err := get("/hello"); err == nil {
		t.Fatal("a request after the drain was still answered")
	}
}
