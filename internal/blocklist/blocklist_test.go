package blocklist

import (
	"net"
	"testing"
)

func TestEmbeddedBogons(t *testing.T) {
	// allowPrivate=true → RFC1918 not blocked
	l := EmbeddedBogons(true)
	if l.Contains("10.0.0.1") {
		t.Error("10.0.0.1 should be allowed when allowPrivate=true")
	}
	if l.Contains("192.168.1.1") {
		t.Error("192.168.1.1 should be allowed when allowPrivate=true")
	}
	if l.Contains("8.8.8.8") {
		t.Error("8.8.8.8 should not be bogon")
	}
	// loopback always blocked
	if !l.Contains("127.0.0.1") {
		t.Error("loopback should be blocked")
	}

	// allowPrivate=false → RFC1918 blocked
	l2 := EmbeddedBogons(false)
	if !l2.Contains("10.0.0.1") {
		t.Error("10.0.0.1 should be blocked when allowPrivate=false")
	}
}

func TestIPv6(t *testing.T) {
	l := New()
	// ::1 loopback
	l.AddIP(net.ParseIP("::1"), "loopback")
	l.Finalize()
	if !l.Contains("::1") {
		t.Error("expected ::1 to be blocked")
	}
	if l.Contains("2001:4860:4860::8888") {
		t.Error("public IPv6 should not be blocked")
	}
}
