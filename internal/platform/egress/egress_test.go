package egress

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	tests := []struct {
		addr string
		what string // "" means it's public, and may be dialed
	}{
		{"93.184.216.34", ""},
		{"1.1.1.1", ""},
		{"172.15.255.255", ""}, // one below the private range
		{"172.32.0.1", ""},     // and one above it
		{"100.63.255.255", ""},
		{"2606:4700:4700::1111", ""},

		{"127.0.0.1", "loopback"},
		{"127.8.8.8", "loopback"},
		{"10.0.0.5", "private"},
		{"172.16.0.1", "private"},
		{"172.31.255.255", "private"},
		{"192.168.1.10", "private"},
		{"169.254.169.254", "link-local"}, // the cloud's metadata service
		{"100.64.0.1", "carrier-grade NAT"},
		{"100.100.100.200", "carrier-grade NAT"}, // one cloud keeps its metadata here
		{"0.0.0.0", "this host"},
		{"192.0.2.1", "for documentation"},
		{"198.18.0.1", "for benchmarking"},
		{"224.0.0.1", "multicast"},
		{"255.255.255.255", "reserved"},

		{"::1", "loopback"},
		{"::", "unspecified"},
		{"::ffff:127.0.0.1", "loopback"}, // IPv4 in IPv6 clothes
		{"::ffff:10.0.0.5", "private"},   // and again
		{"64:ff9b::7f00:1", "NAT64"},     // 127.0.0.1, behind a translator
		{"2002:7f00:1::", "6to4"},        // and inside a tunnel
		{"fd12:3456:789a::1", "private"}, // unique local
		{"fe80::1", "link-local"},
		{"fe80::1%en0", "link-local"},
		{"ff02::1", "multicast"},
		{"2001:db8::1", "for documentation"},
		{"::7f00:1", "reserved"}, // outside 2000::/3
		{"4000::1", "reserved"},
	}
	guard := New()
	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			err := guard.Check(netip.AddrPortFrom(netip.MustParseAddr(tt.addr), 443))
			var refused *Refusal
			switch {
			case tt.what == "" && err != nil:
				t.Fatalf("a public address was refused: %v", err)
			case tt.what != "" && (!errors.As(err, &refused) || refused.What != tt.what):
				t.Fatalf("got %v, want it refused as %s", err, tt.what)
			}
		})
	}
}

// An allowance is one address and one port. Its neighbours stay refused.
func TestAllow(t *testing.T) {
	guard := New(netip.MustParseAddrPort("127.0.0.1:9900"))
	for addr, allowed := range map[string]bool{
		"127.0.0.1:9900":          true,
		"[::ffff:127.0.0.1]:9900": true, // the same address
		"127.0.0.1:8081":          false,
		"127.0.0.2:9900":          false,
		"[::1]:9900":              false,
	} {
		if err := guard.Check(netip.MustParseAddrPort(addr)); (err == nil) != allowed {
			t.Errorf("%s: got %v, want allowed to be %v", addr, err, allowed)
		}
	}
}

// lyingDNS is a name server that answers every question about a name with the
// next address in answers, and then keeps giving the last one. It returns a
// resolver that asks only that server.
func lyingDNS(t *testing.T, answers ...string) *net.Resolver {
	t.Helper()
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	var asked atomic.Int32
	go func() {
		buf := make([]byte, 512)
		for {
			_, from, err := server.ReadFrom(buf)
			if err != nil {
				return
			}
			// The question starts after the 12-byte header: a name, a type, a class.
			end := 12
			for buf[end] != 0 {
				end += int(buf[end]) + 1
			}
			end += 5
			reply := append([]byte(nil), buf[:end]...)
			reply[2], reply[3] = 0x81, 0x80        // this is an answer, and there's no error
			clear(reply[6:12])                     // no answers yet, and nothing else
			if qtype := reply[end-3]; qtype == 1 { // an A record was asked for
				i := min(int(asked.Add(1)), len(answers)) - 1
				ip := netip.MustParseAddr(answers[i]).As4()
				reply[7] = 1
				// The name again, as a pointer; type A, class IN, a TTL of zero, 4 bytes.
				reply = append(reply, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4)
				reply = append(reply, ip[:]...)
			}
			_, _ = server.WriteTo(reply, from)
		}
	}()
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "udp", server.LocalAddr().String())
		},
	}
}

// DNS rebinding: a name that gives a harmless address the first time it's asked,
// and an internal one after that. The guard looks at every connection, so it
// doesn't matter what the name said before.
func TestRebinding(t *testing.T) {
	// A listener that stands in for the harmless address.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	listening := ln.Addr().(*net.TCPAddr).AddrPort()

	// The first answer is the listener, which this guard allows. The second
	// one is its neighbour, 127.0.0.2, which it doesn't.
	guard := New(listening)
	dialer := guard.Dialer(time.Second)
	dialer.Resolver = lyingDNS(t, "127.0.0.1", "127.0.0.2")
	address := net.JoinHostPort("status.acme.test", strconv.Itoa(int(listening.Port())))

	conn, err := dialer.DialContext(t.Context(), "tcp", address)
	if err != nil {
		t.Fatalf("the first answer is allowed, and the dial failed: %v", err)
	}
	conn.Close()

	_, err = dialer.DialContext(t.Context(), "tcp", address)
	var refused *Refusal
	if !errors.As(err, &refused) || refused.Addr != netip.MustParseAddr("127.0.0.2") {
		t.Fatalf("got %v, want the second answer refused", err)
	}
}

// Control only ever gets an IP address and a port. Anything else is refused.
func TestControl(t *testing.T) {
	guard := New()
	if err := guard.Control("tcp4", "93.184.216.34:443", nil); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"localhost:80", "127.0.0.1", ""} {
		if err := guard.Control("tcp4", address, nil); err == nil {
			t.Errorf("%q got through", address)
		}
	}
}
