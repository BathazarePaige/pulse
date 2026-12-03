package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev-marker/pulse/api"
)

// against returns a client for a test server that answers with answer, which
// is told how many requests it has had, this one included. It counts them.
func against(
	t *testing.T, answer func(http.ResponseWriter, *http.Request, int64),
) (*api.ClientWithResponses, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer(w, r, calls.Add(1))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("PULSE_URL", srv.URL)
	t.Setenv("PULSE_API_KEY", "pulse_test")
	t.Setenv("PULSE_TIMEOUT", "200ms")
	c, err := newClient()
	if err != nil {
		t.Fatal(err)
	}
	return c, &calls
}

// The client reads every page, sending each next_cursor back as it came.
func TestEveryPage(t *testing.T) {
	c, calls := against(t, func(w http.ResponseWriter, r *http.Request, _ int64) {
		next := map[string]string{"": `"next_cursor": "b",`, "b": `"next_cursor": "c",`, "c": ""}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{%s "monitors": [{"name": "page %s"}]}`, next[r.URL.Query().Get("cursor")],
			r.URL.Query().Get("cursor"))
	})
	var names []string
	pages, err := every(t.Context(), c, 1, func(m api.Monitor) { names = append(names, m.Name) })
	if err != nil || pages != 3 || calls.Load() != 3 || len(names) != 3 {
		t.Fatalf("%d pages, %d calls, %v (%v), want three of each", pages, calls.Load(), names, err)
	}
}

// A 429 waits as long as Retry-After says, and tries again.
func TestWaitsWhenTold(t *testing.T) {
	c, calls := against(t, func(w http.ResponseWriter, r *http.Request, n int64) {
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"monitors": []}`)
	})
	start := time.Now()
	res, err := c.ListMonitorsWithResponse(t.Context(), &api.ListMonitorsParams{})
	if err != nil || res.StatusCode() != 200 || calls.Load() != 2 || time.Since(start) < time.Second {
		t.Fatalf("got %v (%v) after %d calls in %s, want a 200 after waiting a second", res.Status(), err,
			calls.Load(), time.Since(start))
	}
}

// A create whose answer never comes is tried again with the same key. One
// without a key is never tried twice: that's how monitors get made twice.
func TestRetriesOnlyWithAKey(t *testing.T) {
	var mu sync.Mutex
	var keys []string
	c, calls := against(t, func(w http.ResponseWriter, r *http.Request, n int64) {
		mu.Lock()
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		mu.Unlock()
		if n == 1 {
			time.Sleep(300 * time.Millisecond) // past the client's 200ms: the answer is lost
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"name": "release 2026.12"}`)
	})
	key := "the key"
	body := api.NewMonitor{Name: "release 2026.12", Url: "https://release.acme.test"}
	keyed := &api.CreateMonitorParams{IdempotencyKey: &key}
	res, err := c.CreateMonitorWithResponse(t.Context(), keyed, body)
	if err != nil || res.StatusCode() != 201 || len(keys) != 2 || keys[0] != key || keys[1] != key {
		t.Fatalf("got %v (%v), keys %q, want a 201 on the second try, with the same key", res, err, keys)
	}
	calls.Store(0)
	_, err = c.CreateMonitorWithResponse(t.Context(), &api.CreateMonitorParams{}, body)
	if err == nil || calls.Load() != 1 {
		t.Fatalf("without a key: %d calls (%v), want one, and the error", calls.Load(), err)
	}
}
