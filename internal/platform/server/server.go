// Package server is the HTTP server every Pulse service runs: health checks,
// timeouts and a graceful shutdown.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A Check returns an error when something the service depends on can't serve.
type Check func(ctx context.Context) error

// Server serves a service's routes, plus /healthz and /readyz.
type Server struct {
	log    *slog.Logger
	mux    *http.ServeMux
	checks map[string]Check
	tasks  []task
	debug  string        // where the profiles are served: nowhere, unless it's set
	places chan struct{} // one for every request being served: no limit without

	delay    time.Duration // how long a stopping server keeps serving
	stopping atomic.Bool   // set when it starts to stop: it isn't ready any more
}

// An Option changes how a server runs.
type Option func(*Server)

// A task is background work that runs next to the HTTP server.
type task struct {
	name string
	run  func(ctx context.Context) error
}

// New returns a server that already answers /healthz and /readyz.
func New(log *slog.Logger, opts ...Option) *Server {
	s := &Server{log: log, mux: http.NewServeMux(), checks: map[string]Check{}}
	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.mux.HandleFunc("GET /readyz", s.readyz)
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// healthz says the process is alive. It checks nothing else, on purpose.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// readyz runs every check. It answers 503, and says what's down, when one fails.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	if s.stopping.Load() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"server": "stopping"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	status, res := http.StatusOK, make(map[string]string, len(s.checks))
	for name, check := range s.checks {
		res[name] = "ok"
		if err := check(ctx); err != nil {
			s.log.WarnContext(ctx, "not ready", "check", name, "err", err)
			status, res[name] = http.StatusServiceUnavailable, "down"
		}
	}
	writeJSON(w, status, res)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Handle adds a route. The pattern is net/http's, like "GET /v1/users/{id}".
func (s *Server) Handle(pattern string, h http.Handler) {
	s.mux.Handle(pattern, h)
}

// AddCheck makes /readyz depend on check. Call it before Run.
func (s *Server) AddCheck(name string, check Check) {
	s.checks[name] = check
}

// Go makes Run start a piece of background work next to the HTTP server: a relay,
// a consumer. Its context ends when the service stops. If run returns an error
// before that, the whole service stops, and Run returns that error.
func (s *Server) Go(name string, run func(ctx context.Context) error) {
	s.tasks = append(s.tasks, task{name: name, run: run})
}

// ServeHTTP makes the server a handler itself, so a test can call it without a network.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The write timeout is for a call that ends. A stream lasts until its
	// token runs out, so it has none.
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/connect+") {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	}
	if s.places != nil && counted(r) {
		select {
		case s.places <- struct{}{}:
			defer func() { <-s.places }()
		default:
			refuse(w, r)
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// Run serves on addr until ctx is done. Then it stops taking new requests,
// and gives the ones in flight up to grace to finish.
func (s *Server) Run(ctx context.Context, addr string, grace time.Duration) error {
	// HTTP/1.1, and HTTP/2 without TLS, on one port.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{
		Handler:           s,
		Protocols:         protocols,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.log.Info("listening", "addr", ln.Addr().String())
	// The profiles' own listener, when there is one. It's let go of first when
	// the service stops, like the service's port, so a new copy can take both.
	stopDebug := func() {}
	if s.debug != "" {
		if stopDebug, err = s.serveDebug(); err != nil {
			ln.Close()
			return err
		}
	}

	// The server and the background work stop together, whoever goes first.
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	errc := make(chan error, 1+len(s.tasks))
	go func() { errc <- srv.Serve(ln) }()
	var tasks sync.WaitGroup
	for _, t := range s.tasks {
		tasks.Go(func() {
			if err := t.run(ctx); err != nil {
				errc <- fmt.Errorf("%s: %w", t.name, err)
			}
		})
	}
	var failed error
	select {
	case failed = <-errc:
		stop()
	case <-ctx.Done():
	}

	s.log.Info("shutting down", "grace", grace.String())
	stopDebug()
	if failed == nil {
		s.drain(srv)
	}
	sctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		return errors.Join(failed, err)
	}
	tasks.Wait()
	s.log.Info("stopped")
	return failed
}
