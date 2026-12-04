package probe

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev-marker/pulse/internal/platform/egress"
)

// site starts a test server, and returns it with a Prober that may visit it.
// Test servers listen on 127.0.0.1, so the guard gets an allowance for exactly
// that address and port, and for nothing else on this host.
func site(t *testing.T, h http.HandlerFunc) (*httptest.Server, *Prober) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, New(egress.New(netip.MustParseAddrPort(srv.Listener.Addr().String())))
}

func TestUp(t *testing.T) {
	var agent, cookie atomic.Value
	srv, prober := site(t, func(w http.ResponseWriter, r *http.Request) {
		agent.Store(r.UserAgent())
		cookie.Store(r.Header.Get("Cookie"))
		http.SetCookie(w, &http.Cookie{Name: "seen", Value: "before"})
		time.Sleep(20 * time.Millisecond)
		w.Write([]byte("ok"))
	})
	res := prober.Check(t.Context(), Target{URL: srv.URL, Timeout: time.Second})
	if !res.Up || res.StatusCode != 200 || res.Error != "" {
		t.Fatalf("got %+v, want it up", res)
	}
	if res.RemoteAddr != srv.Listener.Addr().String() {
		t.Fatalf("connected to %q, want the server's own address", res.RemoteAddr)
	}
	// The server took 20 ms to answer. That's time spent waiting for the first byte.
	if res.Connect <= 0 || res.FirstByte < 20*time.Millisecond || res.Total < res.FirstByte || res.TLS != 0 {
		t.Fatalf("timings %+v", res.Timings)
	}
	if !strings.HasPrefix(agent.Load().(string), "Pulse/") {
		t.Fatalf("we said we were %q", agent.Load())
	}
	// A second visit starts from nothing: the cookie from the first isn't sent.
	prober.Check(t.Context(), Target{URL: srv.URL, Timeout: time.Second})
	if cookie.Load() != "" {
		t.Fatalf("the second visit sent a cookie: %q", cookie.Load())
	}
}

func TestTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	prober := New(egress.New(netip.MustParseAddrPort(srv.Listener.Addr().String())))
	// Nobody we trust signed the test server's certificate, and we don't look away.
	res := prober.Check(t.Context(), Target{URL: srv.URL, Timeout: time.Second})
	if res.Up || !strings.Contains(res.Error, "certificate") || res.TLS <= 0 {
		t.Fatalf("got %+v, want it down for its certificate", res)
	}
}

func TestStatus(t *testing.T) {
	tests := []struct {
		name     string
		answer   int
		expected int
		up       bool
	}{
		{"a 200", 200, 0, true},
		{"a 204 is a 2xx", 204, 0, true},
		{"a 500", 500, 0, false},
		{"a 404", 404, 0, false},
		{"a 401, and that's what we wanted", 401, 401, true},
		{"a 200, and we wanted a 401", 200, 401, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, prober := site(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tt.answer) })
			target := Target{URL: srv.URL, Timeout: time.Second, ExpectStatus: tt.expected}
			res := prober.Check(t.Context(), target)
			if res.Up != tt.up || res.StatusCode != tt.answer || (res.Error == "") != tt.up {
				t.Fatalf("got %+v", res)
			}
		})
	}
}

// A server that takes too long is down, the result says what we were waiting
// for, and the check itself is back on time.
func TestTimeout(t *testing.T) {
	srv, prober := site(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	})
	start := time.Now()
	res := prober.Check(t.Context(), Target{URL: srv.URL, Timeout: 200 * time.Millisecond})
	if res.Up || !strings.Contains(res.Error, "timed out") || !strings.Contains(res.Error, "first byte") {
		t.Fatalf("got %+v, want a timeout while waiting for the first byte", res)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("a 200 ms timeout took %s", took)
	}
}

// A body that never ends doesn't keep us: we stop reading at the limit.
func TestBodyLimit(t *testing.T) {
	var sent atomic.Int64
	srv, prober := site(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed) // so the check asks with GET
			return
		}
		chunk := make([]byte, 64<<10)
		for r.Context().Err() == nil {
			n, err := w.Write(chunk)
			if sent.Add(int64(n)); err != nil {
				return
			}
		}
	})
	res := prober.Check(t.Context(), Target{URL: srv.URL, Timeout: 5 * time.Second})
	if !res.Up || res.Total > 2*time.Second {
		t.Fatalf("got %+v, want it up, and soon", res)
	}
	if sent.Load() > 8*maxBody {
		t.Fatalf("the server got to send %d bytes", sent.Load())
	}
}

func TestRedirects(t *testing.T) {
	// A second server on this host. The guard has no allowance for it, so to
	// the prober it's what identity or Postgres would be: internal.
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the prober reached the internal server")
	}))
	defer inside.Close()

	srv, prober := site(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/moved":
			http.Redirect(w, r, "/", http.StatusFound)
		case "/inside":
			http.Redirect(w, r, inside.URL+"/admin", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/file":
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		}
	})
	tests := []struct {
		path string
		up   bool
		why  string
	}{
		{"/moved", true, ""},
		{"/inside", false, "after a redirect, refused: 127.0.0.1 is loopback"},
		{"/loop", false, "redirected more than 3 times"},
		{"/file", false, "the request failed"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			res := prober.Check(t.Context(), Target{URL: srv.URL + tt.path, Timeout: time.Second})
			if res.Up != tt.up || !strings.Contains(res.Error, tt.why) {
				t.Fatalf("got %+v, want up to be %v, and %q", res, tt.up, tt.why)
			}
		})
	}
}

// Without an allowance, nothing on this host can be visited at all, by any
// spelling of its address.
func TestRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the prober reached a server on this host")
	}))
	defer srv.Close()
	_, port, _ := strings.Cut(srv.Listener.Addr().String(), ":")
	prober := New(egress.New())
	spellings := []string{
		"127.0.0.1", "localhost", "127.1", "2130706433", "0x7f.0.0.1", "[::ffff:127.0.0.1]", "0",
	}
	for _, host := range spellings {
		res := prober.Check(t.Context(), Target{URL: "http://" + host + ":" + port, Timeout: time.Second})
		if res.Up || !strings.HasPrefix(res.Error, "refused: ") || res.RemoteAddr != "" {
			t.Errorf("%s: got %+v, want it refused", host, res)
		}
	}
}

// A check asks with HEAD, and asks again with GET when HEAD isn't
// up. A site that won't answer HEAD is still up, and GET has the last word.
func TestHead(t *testing.T) {
	tests := []struct {
		name      string
		head, get int
		method    string
		up        bool
	}{
		{"HEAD works", 200, 200, "HEAD", true},
		{"HEAD isn't allowed", 405, 200, "HEAD,GET", true},
		{"a link signed for GET", 403, 200, "HEAD,GET", true},
		{"down either way", 500, 500, "HEAD,GET", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, prober := site(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					w.WriteHeader(tt.head)
					return
				}
				w.WriteHeader(tt.get)
			})
			res := prober.Check(t.Context(), Target{URL: srv.URL, Timeout: time.Second})
			if res.Method != tt.method || res.Up != tt.up {
				t.Fatalf("asked with %s, up %v: want %s, up %v", res.Method, res.Up, tt.method, tt.up)
			}
		})
	}
}
