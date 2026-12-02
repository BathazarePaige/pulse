// Package egress guards the connections Pulse opens to addresses that somebody
// else chose: a monitor's URL, a webhook, an identity provider. Whatever a name
// resolves to, a connection is only opened to a public address.
package egress

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"syscall"
	"time"
)

// What isn't the public internet, and what each range is. The lists are IANA's
// special-purpose registries for IPv4 and IPv6.
var notPublic = []struct {
	prefix netip.Prefix
	what   string
}{
	{netip.MustParsePrefix("0.0.0.0/8"), "this host"},
	{netip.MustParsePrefix("10.0.0.0/8"), "private"},
	{netip.MustParsePrefix("100.64.0.0/10"), "carrier-grade NAT"},
	{netip.MustParsePrefix("127.0.0.0/8"), "loopback"},
	// Where every cloud keeps its metadata service: 169.254.169.254.
	{netip.MustParsePrefix("169.254.0.0/16"), "link-local"},
	{netip.MustParsePrefix("172.16.0.0/12"), "private"},
	{netip.MustParsePrefix("192.0.0.0/24"), "reserved"},
	{netip.MustParsePrefix("192.0.2.0/24"), "for documentation"},
	{netip.MustParsePrefix("192.88.99.0/24"), "reserved"},
	{netip.MustParsePrefix("192.168.0.0/16"), "private"},
	{netip.MustParsePrefix("198.18.0.0/15"), "for benchmarking"},
	{netip.MustParsePrefix("198.51.100.0/24"), "for documentation"},
	{netip.MustParsePrefix("203.0.113.0/24"), "for documentation"},
	{netip.MustParsePrefix("224.0.0.0/4"), "multicast"},
	{netip.MustParsePrefix("240.0.0.0/4"), "reserved"},

	{netip.MustParsePrefix("::/128"), "unspecified"},
	{netip.MustParsePrefix("::1/128"), "loopback"},
	// These three carry an IPv4 address inside them, and it could be any.
	{netip.MustParsePrefix("64:ff9b::/96"), "NAT64"},
	{netip.MustParsePrefix("64:ff9b:1::/48"), "NAT64"},
	{netip.MustParsePrefix("2002::/16"), "6to4"},
	{netip.MustParsePrefix("2001::/23"), "reserved"},
	{netip.MustParsePrefix("2001:db8::/32"), "for documentation"},
	{netip.MustParsePrefix("3fff::/20"), "for documentation"},
	{netip.MustParsePrefix("fc00::/7"), "private"},
	{netip.MustParsePrefix("fe80::/10"), "link-local"},
	{netip.MustParsePrefix("ff00::/8"), "multicast"},
}

// The only IPv6 space that's handed out for the public internet.
var globalUnicast = netip.MustParsePrefix("2000::/3")

// A Refusal is the error for a connection the guard didn't allow.
type Refusal struct {
	Addr netip.Addr
	What string // what the address is, instead of public: "loopback", "private"
}

func (r *Refusal) Error() string {
	return fmt.Sprintf("egress: %s is %s, and not a public address", r.Addr, r.What)
}

// A Guard decides which addresses a connection may be opened to.
type Guard struct {
	allow []netip.AddrPort
}

// New returns a guard that lets only public addresses through. allow lists
// exceptions, each one an exact address and port: on a laptop there's nothing
// public to test against. It's empty everywhere else.
func New(allow ...netip.AddrPort) *Guard {
	return &Guard{allow: allow}
}

// Check returns a *Refusal unless a connection to addr may be opened.
func (g *Guard) Check(addr netip.AddrPort) error {
	// ::ffff:127.0.0.1 is 127.0.0.1 in IPv6 clothes.
	ip := addr.Addr().Unmap().WithZone("")
	if slices.Contains(g.allow, netip.AddrPortFrom(ip, addr.Port())) {
		return nil
	}
	for _, r := range notPublic {
		if r.prefix.Contains(ip) {
			return &Refusal{Addr: ip, What: r.what}
		}
	}
	if ip.Is6() && !globalUnicast.Contains(ip) {
		return &Refusal{Addr: ip, What: "reserved"}
	}
	return nil
}

// Control is a net.Dialer's Control hook. The dialer calls it for every
// connection, after the name was resolved and before the first packet leaves,
// with the address it's about to connect to.
func (g *Guard) Control(network, address string, _ syscall.RawConn) error {
	addr, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("egress: %q isn't an IP address and a port", address)
	}
	return g.Check(addr)
}

// Dialer returns a dialer that asks the guard before every connection, and
// gives each one up to timeout.
func (g *Guard) Dialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, Control: g.Control}
}
