package authn

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gateway is a fake one: it publishes whatever key set the test puts in keys,
// and counts how often it's asked.
type gateway struct {
	keys    atomic.Pointer[Keys]
	fetches atomic.Int32
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.fetches.Add(1)
	g.keys.Load().ServeHTTP(w, r)
}

func TestRemote(t *testing.T) {
	first, second := NewSigner(NewKey()), NewSigner(NewKey())
	gw := &gateway{}
	keys := first.Keys()
	gw.keys.Store(&keys)
	srv := httptest.NewServer(gw)
	defer srv.Close()

	// The test owns the clock, so nothing here has to sleep.
	now := time.Now()
	remote := NewRemote(srv.URL, slog.New(slog.DiscardHandler))
	remote.now = func() time.Time { return now }
	verifier := NewVerifier(remote)
	check := func(s *Signer) error {
		token, _ := s.Sign(Claims{Subject: "ada"})
		_, err := verifier.Verify(t.Context(), token)
		return err
	}

	// A hundred calls arrive at once, on a service that has just started.
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			if err := check(first); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := gw.fetches.Load(); n != 1 {
		t.Fatalf("a hundred tokens cost %d fetches, want 1", n)
	}

	// The gateway restarts with a new key. Its tokens name a key we've never seen.
	keys = second.Keys()
	gw.keys.Store(&keys)
	if err := check(second); !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("inside the window: got %v, want ErrUnknownKey and no fetch", err)
	}
	now = now.Add(fetchEvery)
	if err := check(second); err != nil {
		t.Fatalf("after the window: %v", err)
	}
	if n := gw.fetches.Load(); n != 2 {
		t.Fatalf("a new key ID cost %d fetches in all, want 2", n)
	}

	// A flood of tokens signed with made-up keys: one more fetch per window, and no more.
	for range 3 {
		now = now.Add(fetchEvery)
		for range 50 {
			if err := check(NewSigner(NewKey())); !errors.Is(err, ErrUnknownKey) {
				t.Fatalf("got %v, want ErrUnknownKey", err)
			}
		}
	}
	if n := gw.fetches.Load(); n != 5 {
		t.Fatalf("150 bad tokens over three windows cost %d fetches in all, want 5", n)
	}

	// The gateway goes away. The keys we have still work, and a new one is our failure.
	srv.Close()
	if err := check(second); err != nil {
		t.Fatalf("a key we already have: %v", err)
	}
	now = now.Add(fetchEvery)
	if err := check(first); !errors.Is(err, ErrNoKeys) {
		t.Fatalf("got %v, want ErrNoKeys", err)
	}
}
