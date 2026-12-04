package server

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Limit makes the server serve at most n requests at once. One more is
// refused at once, with a 503 and Retry-After, in place of waiting in a queue
// until everybody's late. Health checks and streams aren't counted. Zero is
// no limit.
func Limit(n int) Option {
	return func(s *Server) {
		if n > 0 {
			s.places = make(chan struct{}, n)
		}
	}
}

// counted says a request takes one of the places: anything but the health
// checks, and a stream, which lasts as long as it's open.
func counted(r *http.Request) bool {
	switch {
	case r.URL.Path == "/healthz", r.URL.Path == "/readyz":
		return false
	case strings.HasPrefix(r.Header.Get("Content-Type"), "application/connect+"):
		return false
	case r.Header.Get("Accept") == "text/event-stream":
		return false
	}
	return true
}

// refuse says no, quickly, in the caller's own terms: a Connect error for a
// service's client, a problem for anybody else.
func refuse(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "1")
	detail := "too busy right now: try again in a second"
	if r.Header.Get("Connect-Protocol-Version") != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": "unavailable", "message": detail})
		return
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type": "https://pulse.test/problems/unavailable", "title": "Unavailable",
		"status": http.StatusServiceUnavailable, "detail": detail,
	})
}
