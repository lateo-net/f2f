package blocklist

import (
	"bytes"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

// TestEmbeddedBogonsWithLoopback checks that the loopback exception is explicit
// and does not weaken the other embedded ranges or the private-range policy.
func TestEmbeddedBogonsWithLoopback(t *testing.T) {
	allowed := EmbeddedBogonsWithLoopback(true, true)
	if allowed.Contains("127.0.0.1") {
		t.Error("loopback should be allowed when allowLoopback=true")
	}
	if !allowed.Contains("169.254.1.1") {
		t.Error("link-local addresses must remain blocked")
	}
	if allowed.Contains("10.0.0.1") {
		t.Error("private ranges should remain allowed when allowPrivate=true")
	}
	if !EmbeddedBogonsWithLoopback(false, true).Contains("192.168.1.1") {
		t.Error("private ranges must remain blocked when allowPrivate=false")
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

func TestParseP2PIPv6RangesAndCIDR(t *testing.T) {
	input := strings.Join([]string{
		"range:2001:db8::1-2001:db8::10",
		"prefix:2001:db8:1::/64",
		"single:2001:db8:2::1",
		"ipv4:192.0.2.10-192.0.2.20",
	}, "\n")
	l, err := ParseP2P(strings.NewReader(input))
	if err != nil {
		t.Fatalf("ParseP2P returned an error: %v", err)
	}
	blocked := []string{
		"2001:db8::1",
		"2001:db8::10",
		"2001:db8:1::abcd",
		"2001:db8:2::1",
		"192.0.2.15",
	}
	for _, ip := range blocked {
		if !l.Contains(ip) {
			t.Errorf("expected %s to be blocked", ip)
		}
	}
	allowed := []string{"2001:db8::11", "2001:db8:1:1::1", "2001:db8:2::2", "192.0.2.21"}
	for _, ip := range allowed {
		if l.Contains(ip) {
			t.Errorf("expected %s to be allowed", ip)
		}
	}
}

func TestParseP2PRejectsBareAndMalformedEntries(t *testing.T) {
	for _, input := range []string{
		"2001:db8::1-2001:db8::10",
		"2001:db8::1",
		"2001:db8::/64",
		"name:not-an-ip",
	} {
		if _, err := ParseP2P(strings.NewReader(input)); err == nil {
			t.Errorf("expected %q to be rejected", input)
		}
	}
}

func TestIPv6CIDRBoundaryPreservesRange(t *testing.T) {
	l := New()
	if err := l.AddCIDR("::/80", "boundary"); err != nil {
		t.Fatalf("AddCIDR returned an error: %v", err)
	}
	l.Finalize()
	for _, ip := range []string{"::", "::ffff:ffff:ffff"} {
		if !l.Contains(ip) {
			t.Errorf("expected boundary address %s to be blocked", ip)
		}
	}
}

func TestGzipAndMergePreserveIPv6(t *testing.T) {
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := io.WriteString(gz, "gzip:2001:db8:3::/64\n"); err != nil {
		t.Fatalf("writing gzip input: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("closing gzip writer: %v", err)
	}
	first, err := ParseP2P(&compressed)
	if err != nil {
		t.Fatalf("parsing gzip input: %v", err)
	}
	second := New()
	second.AddRange(net.ParseIP("2001:db8:4::1"), net.ParseIP("2001:db8:4::2"), "range")
	merged := Merge(first, second)
	if !merged.Contains("2001:db8:3::1") || !merged.Contains("2001:db8:4::2") {
		t.Error("Merge discarded an IPv6 range")
	}
	if merged.Contains("2001:db8:5::1") {
		t.Error("Merge added an address outside the input ranges")
	}
}

func TestParseP2PRangeCap(t *testing.T) {
	if _, err := parseP2P(strings.NewReader("a:::1\nb:::2\nc:::3\n"), 2); err == nil {
		t.Error("expected the parsed range cap to be enforced")
	}
}

func TestZeroAndMaximumIPv4Ranges(t *testing.T) {
	l := New()
	l.AddRange(net.ParseIP("0.0.0.0"), net.ParseIP("0.0.0.0"), "zero")
	l.AddRange(net.ParseIP("255.255.255.255"), net.ParseIP("255.255.255.255"), "maximum")
	l.Finalize()
	if !l.Contains("0.0.0.0") || !l.Contains("255.255.255.255") {
		t.Error("boundary IPv4 ranges were not preserved")
	}
}

func TestReadLimitedRejectsOverflow(t *testing.T) {
	if _, err := readLimited(strings.NewReader("12345"), 4); err == nil {
		t.Error("expected an oversized input to be rejected")
	}
	data, err := readLimited(strings.NewReader("1234"), 4)
	if err != nil || string(data) != "1234" {
		t.Fatalf("exact-limit input was not accepted: %q, %v", data, err)
	}
}

func TestDownloadRejectsPlainHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "list:192.0.2.1\n")
	}))
	defer server.Close()
	if _, err := Download(server.URL); err == nil {
		t.Error("expected a plain HTTP download URL to be rejected")
	}
	upgraded, err := secureDownloadURL(BluetackLevel1)
	if err != nil || upgraded.Scheme != "https" {
		t.Errorf("known Bluetack URL was not upgraded to HTTPS: %v, %v", upgraded, err)
	}
}

func TestDownloadRejectsRedirects(t *testing.T) {
	var followed atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/list", http.StatusFound)
			return
		}
		followed.Store(true)
		_, _ = io.WriteString(w, "list:192.0.2.1\n")
	}))
	defer server.Close()
	if _, err := downloadWithClient(server.Client(), server.URL+"/start"); err == nil {
		t.Error("expected a redirect response to be rejected")
	}
	if followed.Load() {
		t.Error("the redirect target was fetched")
	}
}
