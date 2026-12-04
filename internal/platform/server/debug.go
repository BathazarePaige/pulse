package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/pprof"
)

// Debug serves Go's profiles on addr, a listener of its own. It's never the
// public port: a profile tells whoever asks what the code is doing, and
// taking one costs the service CPU. Without it, there are no profiles.
func Debug(addr string) Option {
	return func(s *Server) { s.debug = addr }
}

// serveDebug starts the profiles' listener, and returns what stops it.
func (s *Server) serveDebug() (func(), error) {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	ln, err := net.Listen("tcp", s.debug)
	if err != nil {
		return nil, err
	}
	s.log.Info("profiles", "addr", ln.Addr().String())
	srv := &http.Server{Handler: mux}
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			s.log.Warn("profiles stopped", "err", err)
		}
	}()
	return func() { _ = srv.Shutdown(context.Background()) }, nil
}
