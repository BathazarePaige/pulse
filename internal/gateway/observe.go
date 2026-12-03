package gateway

import (
	"net/http"
	"time"

	"github.com/dev-marker/pulse/internal/platform/rpc"
)

// observe gives every request an ID of our own, and writes one log line when it's done.
func (a *API) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, id := time.Now(), rpc.NewRequestID()
		w.Header().Set(rpc.HeaderRequestID, id)
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(rpc.WithRequestID(r.Context(), id)))
		a.log.InfoContext(r.Context(), "http", "method", r.Method, "path", r.URL.Path,
			"status", rec.status, "ms", time.Since(start).Milliseconds(), "request_id", id)
	})
}

// recorder remembers the status a handler wrote, for the log line.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the real writer, to flush a stream.
func (r *recorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
