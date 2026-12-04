package server

import (
	"net/http"
	"time"
)

// Drain makes a stopping server keep serving for delay before it lets go, so
// callers that haven't heard it's stopping still get their answers.
func Drain(delay time.Duration) Option {
	return func(s *Server) { s.delay = delay }
}

// drain is the first half of a stop. The server says it isn't ready, asks its
// clients to stop reusing connections, and waits while they move to other copies.
func (s *Server) drain(srv *http.Server) {
	s.stopping.Store(true)
	srv.SetKeepAlivesEnabled(false)
	if s.delay > 0 {
		s.log.Info("draining", "for", s.delay.String())
		time.Sleep(s.delay)
	}
}
