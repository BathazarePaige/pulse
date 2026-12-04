package rpc

import (
	"cmp"
	"context"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// LookupEvery is how often a service's name is looked up again, so copies that
// start or stop are seen within a couple of seconds.
const LookupEvery = 2 * time.Second

// spread sends each call to the next address its host's name has: every copy
// of a service, when the name is a headless Service in a cluster. A plain
// Service balances connections, and HTTP/2 puts every call on one connection.
type spread struct {
	next   http.RoundTripper
	lookup func(ctx context.Context, host string) ([]string, error)
	every  time.Duration
	names  sync.Map // host -> *name
}

// A name is what the resolver last said about one host, and when it said it.
type name struct {
	mu   sync.Mutex
	ips  []string
	at   time.Time
	turn atomic.Uint64
}

func (s *spread) RoundTrip(r *http.Request) (*http.Response, error) {
	host := r.URL.Hostname()
	// An address, or this computer, is one copy: nothing to spread.
	if _, err := netip.ParseAddr(host); err == nil || host == "localhost" {
		return s.next.RoundTrip(r)
	}
	v, _ := s.names.LoadOrStore(host, &name{})
	n := v.(*name)
	ips := n.fresh(r.Context(), host, s)
	if len(ips) == 0 {
		return s.next.RoundTrip(r)
	}
	// The next copy in turn. The Host header keeps the service's name.
	ip := ips[n.turn.Add(1)%uint64(len(ips))]
	r = r.Clone(r.Context())
	r.URL.Host = net.JoinHostPort(ip, cmp.Or(r.URL.Port(), "80"))
	return s.next.RoundTrip(r)
}

// fresh returns the name's addresses, asking the resolver again when they're
// older than every. When it can't answer, the addresses we had still stand.
func (n *name) fresh(ctx context.Context, host string, s *spread) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if time.Since(n.at) < s.every {
		return n.ips
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if ips, err := s.lookup(ctx, host); err == nil && len(ips) > 0 {
		slices.Sort(ips)
		n.ips = ips
	}
	n.at = time.Now()
	return n.ips
}
