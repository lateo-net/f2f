package main

import (
	"net"
	"net/netip"
	"testing"
)

// ipNetForTest builds an interface address for deterministic selection tests.
func ipNetForTest(addr string) *net.IPNet {
	return &net.IPNet{IP: net.ParseIP(addr)}
}

func TestAdvertisedListenAddrFromSelectsSameFamily(t *testing.T) {
	addrs := []net.Addr{
		ipNetForTest("192.168.1.20"),
		ipNetForTest("2001:db8::20"),
		ipNetForTest("fd00::20"),
	}
	tests := []struct {
		name string
		addr string
		want string
	}{
		{name: "ipv4 wildcard", addr: "0.0.0.0:40000", want: "192.168.1.20:40000"},
		{name: "ipv6 wildcard", addr: "[::]:40000", want: "192.168.1.20:40000"},
		{name: "ipv6 specific", addr: "[2001:db8::30]:40000", want: "[2001:db8::30]:40000"},
		{name: "ipv6 zone", addr: "[fe80::1%lo]:40000", want: "[fe80::1%lo]:40000"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := advertisedListenAddrFrom(tc.addr, addrs); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAdvertisedListenAddrFromUsesIPv6Fallback(t *testing.T) {
	addrs := []net.Addr{ipNetForTest("2001:db8::20")}
	if got, want := advertisedListenAddrFrom("[::]:40000", addrs), "[2001:db8::20]:40000"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAdvertisedListenAddrFromFiltersUnsupportedCandidates(t *testing.T) {
	addrs := []net.Addr{
		ipNetForTest("::1"),
		ipNetForTest("fe80::1"),
		ipNetForTest("192.168.1.20"),
	}
	noZone := func(netip.Addr) (string, bool) { return "", false }
	if got, want := advertisedListenAddrFromWithZone("[::]:40000", addrs, noZone), "192.168.1.20:40000"; got != want {
		t.Fatalf("got %q, want IPv4 LAN address %q", got, want)
	}
	if got, want := advertisedListenAddrFrom("0.0.0.0:40000", addrs), "192.168.1.20:40000"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAdvertisedListenAddrFromWithZone(t *testing.T) {
	addrs := []net.Addr{&net.IPAddr{IP: net.ParseIP("fe80::1")}}
	zoneFor := func(netip.Addr) (string, bool) { return "test0", true }
	if got, want := advertisedListenAddrFromWithZone("[::]:40000", addrs, zoneFor), "[fe80::1%test0]:40000"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAdvertisedListenAddrFromEmptyHost(t *testing.T) {
	t.Run("ipv6", func(t *testing.T) {
		addrs := []net.Addr{ipNetForTest("fd00::20")}
		noZone := func(netip.Addr) (string, bool) { return "", false }
		if got, want := advertisedListenAddrFromWithZone(":40000", addrs, noZone), "[fd00::20]:40000"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
	t.Run("ipv4 first", func(t *testing.T) {
		addrs := []net.Addr{ipNetForTest("fd00::20"), ipNetForTest("192.168.1.20")}
		noZone := func(netip.Addr) (string, bool) { return "", false }
		if got, want := advertisedListenAddrFromWithZone(":40000", addrs, noZone), "192.168.1.20:40000"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
	t.Run("link local zone", func(t *testing.T) {
		addrs := []net.Addr{ipNetForTest("fe80::1")}
		zoneFor := func(netip.Addr) (string, bool) { return "test0", true }
		if got, want := advertisedListenAddrFromWithZone(":40000", addrs, zoneFor), "[fe80::1%test0]:40000"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

func TestClientListensOnIPv6Loopback(t *testing.T) {
	c := &Client{config: Config{ListenAddr: "[::1]:0", ServerURL: "http://127.0.0.1:1"}}
	if err := c.startListener(); err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	t.Cleanup(func() {
		c.mu.Lock()
		ln := c.ln
		c.ln = nil
		c.mu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
	})

	c.mu.RLock()
	addr := c.config.ListenAddr
	c.mu.RUnlock()
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		t.Fatal(err)
	}
	if !ip.Is6() || !ip.IsLoopback() {
		t.Fatalf("listener address %q is not IPv6 loopback", addr)
	}
}
