// Package probe is one visit to a customer's address: an HTTP request, built
// on purpose, that says whether the address is up and where the time went.
package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dev-marker/pulse/internal/platform/egress"
)

// Limits of our own. They hold whatever deadline a caller brings.
const (
	connectTimeout   = 5 * time.Second  // to look the name up and open the connection
	tlsTimeout       = 5 * time.Second  // for the TLS handshake
	firstByteTimeout = 30 * time.Second // from the request sent to the first byte back
	maxRedirects     = 3                // hops we follow before we call it down
	maxHeader        = 64 << 10         // bytes of response headers we accept
	maxBody          = 1 << 20          // bytes of the body we read, and throw away

	// Who's knocking, for the people who read their access logs.
	userAgent = "Pulse/1.0 (uptime check; +https://pulse.test/checks)"
)

// A Target is what one check visits.
type Target struct {
	URL          string
	Timeout      time.Duration // for the whole visit
	ExpectStatus int           // the status code that counts as up; 0 means any 2xx
	Head         bool          // ask with HEAD first, and GET only when HEAD can't say
}

// A Result is what one visit found. There's always one: a visit that fails is
// a result too, with Up false and the reason in Error.
type Result struct {
	StartedAt  time.Time
	Method     string // how we asked: GET, HEAD, or HEAD and then GET
	Up         bool
	StatusCode int    // 0 when no response came
	Error      string // why it's down, in words a customer can read
	RemoteAddr string // the address we really connected to
	Timings
}

// Timings says where the time of one visit went.
type Timings struct {
	DNS       time.Duration // looking the name up
	Connect   time.Duration // opening the connection
	TLS       time.Duration // the TLS handshake
	FirstByte time.Duration // from the request sent to the first byte back
	Total     time.Duration // all of it, the body included
}

// A Prober visits addresses. One is enough for a whole service.
type Prober struct {
	client *http.Client
}

var errTooManyRedirects = errors.New("too many redirects")

// New returns a Prober. Every connection it opens goes through the guard: the
// first one of a visit, and the one behind every redirect.
func New(guard *egress.Guard) *Prober {
	dialer := guard.Dialer(connectTimeout)
	transport := &http.Transport{
		DialContext:            dialer.DialContext,
		TLSHandshakeTimeout:    tlsTimeout,
		ResponseHeaderTimeout:  firstByteTimeout,
		MaxResponseHeaderBytes: maxHeader,
		// A new connection for every visit. A check should see what a new visitor
		// sees, and one tenant's check never rides on another tenant's connection.
		DisableKeepAlives: true,
		// And no Proxy. The default transport would read one from the
		// environment, and then we'd be checking the proxy's address.
	}
	return &Prober{client: &http.Client{
		Transport: transport,
		// No cookie jar either: nothing one visit learns is sent with the next.
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return errTooManyRedirects
			}
			return nil
		},
	}}
}

// Check visits t, and takes t.Timeout at most.
func (p *Prober) Check(ctx context.Context, t Target) Result {
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	if !t.Head {
		return p.ask(ctx, t, http.MethodGet)
	}
	res := p.ask(ctx, t, http.MethodHead)
	// HEAD may make a check cheaper, and never make it fail: anything but up
	// is asked again with GET, and GET has the last word.
	if res.Up {
		return res
	}
	res = p.ask(ctx, t, http.MethodGet)
	res.Method = "HEAD,GET"
	return res
}

// ask makes one request to t's address, with method.
func (p *Prober) ask(ctx context.Context, t Target, method string) Result {
	v := &visit{start: time.Now(), step: "the name resolved"}
	res := Result{StartedAt: v.start.UTC(), Method: method}

	ctx = httptrace.WithClientTrace(ctx, v.trace())
	req, err := http.NewRequestWithContext(ctx, method, t.URL, nil)
	if err != nil {
		res.Error = "the address isn't one we can visit"
		return res
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := p.client.Do(req)
	if err == nil {
		res.StatusCode = resp.StatusCode
		// What a visitor would wait for, up to a limit. We keep none of it.
		_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		resp.Body.Close()
	}
	res.Timings, res.RemoteAddr = v.done()
	switch {
	case err != nil:
		res.Error = v.reason(err, req.URL.String())
	case t.ExpectStatus == 0 && (res.StatusCode < 200 || res.StatusCode > 299):
		res.Error = fmt.Sprintf("answered %d, and up means a 2xx", res.StatusCode)
	case t.ExpectStatus != 0 && res.StatusCode != t.ExpectStatus:
		res.Error = fmt.Sprintf("answered %d, and up means %d", res.StatusCode, t.ExpectStatus)
	}
	res.Up = res.Error == ""
	return res
}

// A visit keeps the clock of one check. The HTTP client calls its hooks as the
// request moves along. A redirect makes them fire again, so the durations add
// up over the hops.
type visit struct {
	mu     sync.Mutex // the dialer can try two addresses at once
	start  time.Time
	step   string    // what we're waiting for right now
	since  time.Time // when that began
	remote string
	t      Timings
}

// begin starts the clock for a step.
func (v *visit) begin(step string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.step, v.since = step, time.Now()
}

// end adds the time since begin to d.
func (v *visit) end(d *time.Duration) {
	v.mu.Lock()
	defer v.mu.Unlock()
	*d += time.Since(v.since)
}

func (v *visit) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart:     func(httptrace.DNSStartInfo) { v.begin("the name resolved") },
		DNSDone:      func(httptrace.DNSDoneInfo) { v.end(&v.t.DNS) },
		ConnectStart: func(_, _ string) { v.begin("the connection opened") },
		ConnectDone: func(_, _ string, err error) {
			// A name can have several addresses. Only the one that answers counts.
			if err == nil {
				v.end(&v.t.Connect)
			}
		},
		GotConn: func(info httptrace.GotConnInfo) {
			v.mu.Lock()
			defer v.mu.Unlock()
			v.remote = info.Conn.RemoteAddr().String()
		},
		TLSHandshakeStart: func() { v.begin("the TLS handshake ended") },
		TLSHandshakeDone:  func(tls.ConnectionState, error) { v.end(&v.t.TLS) },
		WroteRequest:      func(httptrace.WroteRequestInfo) { v.begin("the first byte") },
		GotFirstResponseByte: func() {
			v.end(&v.t.FirstByte)
			v.begin("the body ended")
		},
	}
}

// done stops the clock.
func (v *visit) done() (Timings, string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.t.Total = time.Since(v.start)
	return v.t, v.remote
}

// reason turns the HTTP client's error into a sentence for the customer. It
// never passes Go's own text on: that one names our side of the connection.
func (v *visit) reason(err error, asked string) string {
	var why string
	var refusal *egress.Refusal
	var timeout net.Error
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	switch {
	case errors.As(err, &refusal):
		why = fmt.Sprintf("refused: %s is %s", refusal.Addr, refusal.What)
	case errors.Is(err, errTooManyRedirects):
		return fmt.Sprintf("redirected more than %d times", maxRedirects)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		v.mu.Lock()
		took := time.Since(v.start).Round(100 * time.Millisecond)
		why = fmt.Sprintf("timed out after %s, before %s", took, v.step)
		v.mu.Unlock()
	case errors.As(err, &dns):
		why = "the name doesn't resolve"
	case errors.As(err, &cert):
		why = "the TLS certificate doesn't check out: " + cert.Err.Error()
	case errors.Is(err, syscall.ECONNREFUSED):
		why = "the connection was refused"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		why = "there's no route to that address"
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		why = "the connection closed without an answer"
	case strings.Contains(err.Error(), "malformed HTTP"):
		why = "something answered, and it wasn't HTTP"
	default:
		why = "the request failed"
	}
	// The error names the address that failed. After a redirect, that isn't
	// the one the monitor asked for.
	if failed := new(url.Error); errors.As(err, &failed) && failed.URL != asked {
		return "after a redirect, " + why
	}
	return why
}
