package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/dev-marker/pulse/api"
)

// newClient returns a client for Pulse's public API, generated from the
// contract, the way a customer would use it: the address in PULSE_URL, an API
// key in PULSE_API_KEY, and every try given PULSE_TIMEOUT to answer.
func newClient() (*api.ClientWithResponses, error) {
	key := os.Getenv("PULSE_API_KEY")
	if key == "" {
		return nil, errors.New("PULSE_API_KEY: set it to an API key from Pulse's settings")
	}
	wait, err := time.ParseDuration(cmp.Or(os.Getenv("PULSE_TIMEOUT"), "10s"))
	if err != nil {
		return nil, fmt.Errorf("PULSE_TIMEOUT: %w", err)
	}
	return api.NewClientWithResponses(cmp.Or(os.Getenv("PULSE_URL"), "http://localhost:8080"),
		api.WithHTTPClient(&http.Client{Transport: &patient{next: http.DefaultTransport, wait: wait}}),
		api.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("User-Agent", "pulse-cli/1")
			return nil
		}))
}

// patient is how a good client talks to an API that protects itself. Every
// try gets its own time limit. A 429 waits as long as Retry-After says, and
// tries again. A try with no answer, or a 502, 503 or 504, is tried again only
// when that's safe: a GET, or a request with an Idempotency-Key.
type patient struct {
	next http.RoundTripper
	wait time.Duration // how long one try may take
}

// tries is the most a request is sent.
const tries = 5

func (p *patient) RoundTrip(req *http.Request) (*http.Response, error) {
	safe := req.Method == http.MethodGet || req.Header.Get("Idempotency-Key") != ""
	for try := 1; ; try++ {
		res, err := p.once(req)
		pause, why := again(res, err, safe, try)
		if pause < 0 || try == tries {
			return res, err
		}
		if res != nil {
			res.Body.Close()
		}
		// Up to half of it again, at random, so a crowd of clients spreads out.
		pause += rand.N(pause/2 + 1)
		fmt.Fprintf(os.Stderr, "pulse: %s, so trying again in %s\n", why, pause.Round(time.Millisecond))
		select {
		case <-time.After(pause):
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
}

// once sends one try of req, with its own time limit, and a body of its own.
func (p *patient) once(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), p.wait)
	try := req.Clone(ctx)
	if req.GetBody != nil {
		try.Body, _ = req.GetBody()
	}
	res, err := p.next.RoundTrip(try)
	if err != nil {
		cancel()
		return nil, err
	}
	res.Body = &closer{ReadCloser: res.Body, cancel: cancel}
	return res, nil
}

// again says how long to wait before the next try, or -1 for none, and why.
func again(res *http.Response, err error, safe bool, try int) (time.Duration, string) {
	switch {
	case res != nil && res.StatusCode == http.StatusTooManyRequests:
		secs, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		return time.Duration(max(secs, 1)) * time.Second, "429, and Retry-After says " + strconv.Itoa(secs)
	case !safe:
		return -1, ""
	case err != nil:
		return time.Duration(try) * time.Second, "no answer"
	case res.StatusCode == http.StatusBadGateway, res.StatusCode == http.StatusServiceUnavailable,
		res.StatusCode == http.StatusGatewayTimeout:
		return time.Duration(try) * time.Second, res.Status
	}
	return -1, ""
}

// closer ends a try's time limit when its body is closed, and not before.
type closer struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *closer) Close() error {
	defer c.cancel()
	return c.ReadCloser.Close()
}
