package gateway

import (
	"net/http"
	"time"

	"github.com/dev-marker/pulse/internal/platform/rpc"
)

// observe gives every request an ID of our own, and writes one log line when it's done.
// Where the request came from goes with it to every service it reaches.
func (a *API) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, id := time.Now(), rpc.NewRequestID()
		w.Header().Set(rpc.HeaderRequestID, id)
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		ctx := rpc.WithOrigin(r.Context(), a.origin(r))
		next.ServeHTTP(rec, r.WithContext(rpc.WithRequestID(ctx, id)))
		a.log.InfoContext(r.Context(), "http", "method", r.Method, "path", r.URL.Path,
			"status", rec.status, "ms", time.Since(start).Milliseconds(), "request_id", id)
	})
}

// origin is where a request came from: the address we worked out ourselves,
// and the first 200 bytes of what the client says it is. Neither comes from
// the body, and nothing behind us decides anything on them.
func (a *API) origin(r *http.Request) rpc.Origin {
	client := r.UserAgent()
	if len(client) > 200 {
		client = client[:200]
	}
	o := rpc.Origin{Client: client}
	if addr := a.client(r); addr.IsValid() {
		o.Address = addr.String()
	}
	return o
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
