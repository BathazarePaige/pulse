package gateway

import (
	"net/http"
	"net/netip"
	"strings"
)

// Behind tells the gateway which proxies stand in front of it, like a load
// balancer. Only they may say who the client is. With none, nobody may.
func (a *API) Behind(proxies []netip.Prefix) *API {
	a.proxies = proxies
	return a
}

// client returns the address a request really came from. It starts with the
// connection's own address. When that's one of our proxies, the request's
// X-Forwarded-For says who the proxy heard it from, and we walk it from the
// right, past every proxy of ours, to the first address we don't run. What's
// left of that is whatever the caller typed, so we never read it.
func (a *API) client(r *http.Request) netip.Addr {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	addr := peer.Addr().Unmap()
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && a.trusted(addr); i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		addr = hop.Unmap()
	}
	return addr
}

// trusted reports whether addr is one of our proxies.
func (a *API) trusted(addr netip.Addr) bool {
	for _, proxy := range a.proxies {
		if proxy.Contains(addr) {
			return true
		}
	}
	return false
}
