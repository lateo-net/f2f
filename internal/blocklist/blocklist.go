package blocklist

// Manages IP ranges that must be rejected.
// Embedded bogons + local PeerGuardian files + optional remote lists.

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	// maxP2PBytes bounds the decompressed input to a local or remote list.
	maxP2PBytes = 64 * 1024 * 1024
	// maxDownloadBytes bounds a compressed response before it is parsed.
	maxDownloadBytes = 16 * 1024 * 1024
	// maxP2PRanges bounds the in-memory representation independently of the
	// compressed and decompressed byte limits.
	maxP2PRanges = 1 << 20
)

// Range is an inclusive IPv4 range.
type Range struct {
	Start uint32
	End   uint32
	Name  string
}

// range6 is an inclusive IPv6 range. A fixed-size representation avoids
// depending on net.IPNet prefixes when a list contains arbitrary ranges.
type range6 struct {
	start [16]byte
	end   [16]byte
}

type List struct {
	ranges  []Range
	ranges6 []range6
	sorted  bool
}

// New returns an empty blocklist.
func New() *List {
	return &List{}
}

// ipToUint32 converts an IPv4 address to its numeric representation.
func ipToUint32(ip net.IP) uint32 {
	ip = ip.To4()
	if ip == nil {
		return 0
	}
	return uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3])
}

// ipv6Bytes copies any 128-bit IP representation into a fixed-size array.
// Unlike To4-based family checks, this also handles an IPv6 range whose last
// address happens to have the IPv4-mapped form.
func ipv6Bytes(ip net.IP) ([16]byte, bool) {
	var out [16]byte
	if ip == nil {
		return out, false
	}
	v := ip.To16()
	if v == nil {
		return out, false
	}
	copy(out[:], v)
	return out, true
}

// ipv6NetRange expands a CIDR network into its inclusive first and last
// addresses. It is used instead of storing only prefixes so that ranges read
// from PeerGuardian files are not lost during a merge.
func ipv6NetRange(network *net.IPNet) (net.IP, net.IP, bool) {
	if network == nil || len(network.Mask) != net.IPv6len {
		return nil, nil, false
	}
	ones, bits := network.Mask.Size()
	if bits != 128 || ones < 0 {
		return nil, nil, false
	}
	ip := network.IP.To16()
	if ip == nil || network.IP.To4() != nil {
		return nil, nil, false
	}
	start := make(net.IP, net.IPv6len)
	copy(start, ip)
	for i := range start {
		start[i] &= network.Mask[i]
	}
	end := make(net.IP, net.IPv6len)
	for i := range end {
		end[i] = start[i] | ^network.Mask[i]
	}
	return start, end, true
}

// contains4 reports whether a numeric IPv4 address is in the list.
func (l *List) contains4(v uint32) bool {
	if !l.sorted {
		for _, r := range l.ranges {
			if r.Start <= v && v <= r.End {
				return true
			}
		}
		return false
	}
	i := sort.Search(len(l.ranges), func(i int) bool {
		return l.ranges[i].End >= v
	})
	return i < len(l.ranges) && l.ranges[i].Start <= v && v <= l.ranges[i].End
}

// contains6 reports whether a 128-bit address is in the list.
func (l *List) contains6(v [16]byte) bool {
	if !l.sorted {
		for _, r := range l.ranges6 {
			if bytes.Compare(v[:], r.start[:]) >= 0 && bytes.Compare(v[:], r.end[:]) <= 0 {
				return true
			}
		}
		return false
	}
	i := sort.Search(len(l.ranges6), func(i int) bool {
		return bytes.Compare(l.ranges6[i].end[:], v[:]) >= 0
	})
	return i < len(l.ranges6) && bytes.Compare(l.ranges6[i].start[:], v[:]) <= 0
}

// Contains reports whether the IP (v4 or v6) is in the list. A textual
// IPv4-mapped IPv6 address is checked in both families so a broad native IPv6
// range cannot be bypassed by writing the same address in mapped form.
func (l *List) Contains(ipStr string) bool {
	ipStr = strings.TrimSpace(ipStr)
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	if ip.To4() != nil {
		if l.contains4(ipToUint32(ip)) {
			return true
		}
		if strings.Contains(ipStr, ":") {
			if v, ok := ipv6Bytes(ip); ok {
				return l.contains6(v)
			}
		}
		return false
	}
	v, ok := ipv6Bytes(ip)
	return ok && l.contains6(v)
}

// addRange6 adds an explicitly IPv6 range. It is separate from AddRange so
// CIDR expansion can preserve native IPv6 ranges that cross the mapped-address
// boundary without confusing an IPv4 endpoint with an IPv6 one.
func (l *List) addRange6(start, end net.IP) bool {
	s, ok := ipv6Bytes(start)
	if !ok {
		return false
	}
	e, ok := ipv6Bytes(end)
	if !ok {
		return false
	}
	if bytes.Compare(s[:], e[:]) > 0 {
		s, e = e, s
	}
	l.ranges6 = append(l.ranges6, range6{start: s, end: e})
	l.sorted = false
	return true
}

// AddRange adds an inclusive IPv4 or IPv6 range. Invalid or mixed-family
// endpoints are ignored, as malformed input must not become a broad range.
func (l *List) AddRange(start, end net.IP, name string) {
	if start == nil || end == nil {
		return
	}
	if start.To4() != nil || end.To4() != nil {
		if start.To4() == nil || end.To4() == nil {
			return
		}
		s := ipToUint32(start)
		e := ipToUint32(end)
		if s > e {
			s, e = e, s
		}
		l.ranges = append(l.ranges, Range{Start: s, End: e, Name: name})
		l.sorted = false
		return
	}
	l.addRange6(start, end)
}

// AddIP adds a single IPv4 or IPv6 address.
func (l *List) AddIP(ip net.IP, name string) {
	l.AddRange(ip, ip, name)
}

// AddCIDR parses and adds one IPv4 or IPv6 CIDR range to the list.
func (l *List) AddCIDR(cidr string, name string) error {
	_, network, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil {
		return fmt.Errorf("invalid IP range %q: %w", cidr, err)
	}
	if network.IP.To4() != nil {
		ones, bits := network.Mask.Size()
		if bits == 128 {
			// ParseCIDR retains a 128-bit mask for IPv4-mapped IPv6
			// addresses. Convert it to the corresponding IPv4 prefix.
			if ones < 96 {
				return fmt.Errorf("IPv4-mapped IPv6 range %q extends outside the mapped address space", cidr)
			}
			ones -= 96
		} else if bits != 32 {
			return fmt.Errorf("unsupported address mask in %q", cidr)
		}
		mask := net.CIDRMask(ones, 32)
		start := network.IP.To4().Mask(mask)
		if start == nil {
			return fmt.Errorf("invalid IPv4 range %q", cidr)
		}
		end := make(net.IP, net.IPv4len)
		for i := range end {
			end[i] = start[i] | ^mask[i]
		}
		l.AddRange(start, end, name)
		return nil
	}

	start, end, ok := ipv6NetRange(network)
	if !ok || !l.addRange6(start, end) {
		return fmt.Errorf("invalid IPv6 range %q", cidr)
	}
	return nil
}

// ParseCIDRs builds a range list from configured CIDRs, rejecting the entire
// configuration if any entry is invalid or the list exceeds its safety cap.
func ParseCIDRs(cidrs []string) (*List, error) {
	const maxConfiguredRanges = 4096
	if len(cidrs) > maxConfiguredRanges {
		return nil, fmt.Errorf("too many configured IP ranges: maximum is %d", maxConfiguredRanges)
	}
	list := New()
	for i, cidr := range cidrs {
		if strings.TrimSpace(cidr) == "" {
			return nil, fmt.Errorf("IP range %d is empty", i+1)
		}
		if err := list.AddCIDR(cidr, "admin whitelist"); err != nil {
			return nil, fmt.Errorf("IP range %d: %w", i+1, err)
		}
	}
	list.Finalize()
	return list, nil
}

// Finalize sorts and optionally merges overlapping ranges. IPv4 and IPv6
// ranges are finalized independently because their address sizes differ.
func (l *List) Finalize() {
	sort.Slice(l.ranges, func(i, j int) bool {
		if l.ranges[i].Start == l.ranges[j].Start {
			return l.ranges[i].End < l.ranges[j].End
		}
		return l.ranges[i].Start < l.ranges[j].Start
	})
	if len(l.ranges) > 0 {
		merged := make([]Range, 0, len(l.ranges))
		merged = append(merged, l.ranges[0])
		for _, r := range l.ranges[1:] {
			last := &merged[len(merged)-1]
			// Avoid last.End+1 overflowing when the last range ends at
			// 255.255.255.255.
			if r.Start <= last.End || (last.End != ^uint32(0) && r.Start == last.End+1) {
				if r.End > last.End {
					last.End = r.End
				}
				continue
			}
			merged = append(merged, r)
		}
		l.ranges = merged
	}

	sort.Slice(l.ranges6, func(i, j int) bool {
		if c := bytes.Compare(l.ranges6[i].start[:], l.ranges6[j].start[:]); c != 0 {
			return c < 0
		}
		return bytes.Compare(l.ranges6[i].end[:], l.ranges6[j].end[:]) < 0
	})
	if len(l.ranges6) > 0 {
		merged := make([]range6, 0, len(l.ranges6))
		merged = append(merged, l.ranges6[0])
		for _, r := range l.ranges6[1:] {
			last := &merged[len(merged)-1]
			if bytes.Compare(r.start[:], last.end[:]) <= 0 {
				if bytes.Compare(r.end[:], last.end[:]) > 0 {
					last.end = r.end
				}
				continue
			}
			merged = append(merged, r)
		}
		l.ranges6 = merged
	}
	l.sorted = true
	log.Printf("blocklist: %d IPv4 ranges and %d IPv6 ranges after merge", len(l.ranges), len(l.ranges6))
}

// readLimited reads at most limit bytes and reports an error if the input has
// more. The extra byte lets callers distinguish an exact-limit input from an
// oversized one without unbounded allocation.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("blocklist data exceeds %d bytes", limit)
	}
	return data, nil
}

// parseP2PRange parses an inclusive range without interpreting any colons in
// the surrounding entry. force6 is true when both endpoints were written as
// IPv6, including a range crossing the IPv4-mapped boundary. A mixed IPv4/IPv6
// range is rejected instead of being broadened or silently converted.
func parseP2PRange(value string) (start, end net.IP, force6, ok bool) {
	parts := strings.Split(value, "-")
	if len(parts) != 2 {
		return nil, nil, false, false
	}
	startText := strings.TrimSpace(parts[0])
	endText := strings.TrimSpace(parts[1])
	start = net.ParseIP(startText)
	end = net.ParseIP(endText)
	if start == nil || end == nil {
		return nil, nil, false, false
	}
	if strings.Contains(startText, ":") && strings.Contains(endText, ":") {
		return start, end, true, true
	}
	if (start.To4() == nil) != (end.To4() == nil) {
		return nil, nil, false, false
	}
	return start, end, false, true
}

// isBareP2PValue recognizes an address, range, or CIDR without a name. Such
// lines are rejected: trying to split their IPv6 colons could turn one address
// into a different, much broader range.
func isBareP2PValue(value string) bool {
	if net.ParseIP(value) != nil {
		return true
	}
	if _, _, err := net.ParseCIDR(value); err == nil {
		return true
	}
	_, _, _, ok := parseP2PRange(value)
	return ok
}

// parseP2PLine parses one named PeerGuardian entry. The first colon is the
// name delimiter; a whole-line bare IPv6 value is rejected before this split,
// so malformed input cannot be reinterpreted as another range.
func parseP2PLine(l *List, line string) error {
	if isBareP2PValue(line) {
		return fmt.Errorf("unnamed IP entry")
	}
	colon := strings.IndexByte(line, ':')
	if colon <= 0 {
		return fmt.Errorf("expected Name:address")
	}
	name := line[:colon]
	rest := strings.TrimSpace(line[colon+1:])
	if rest == "" {
		return fmt.Errorf("missing IP value")
	}
	if strings.Contains(rest, "/") {
		if err := l.AddCIDR(rest, name); err != nil {
			return err
		}
		return nil
	}
	if start, end, force6, ok := parseP2PRange(rest); ok {
		if force6 {
			if !l.addRange6(start, end) {
				return fmt.Errorf("invalid IPv6 range")
			}
		} else {
			l.AddRange(start, end, name)
		}
		return nil
	}
	if ip := net.ParseIP(rest); ip != nil {
		l.AddIP(ip, name)
		return nil
	}
	return fmt.Errorf("invalid IP value %q", rest)
}

// ParseP2P reads PeerGuardian text format (optionally gzipped). It accepts
// inclusive ranges, single addresses, and CIDRs for both IPv4 and IPv6.
func ParseP2P(r io.Reader) (*List, error) {
	return parseP2P(r, maxP2PRanges)
}

// parseP2P is the bounded implementation, with a separate range limit so the
// cap can be tested without allocating a million entries.
func parseP2P(r io.Reader, maxRanges int) (*List, error) {
	if r == nil {
		return nil, fmt.Errorf("nil blocklist reader")
	}
	if maxRanges <= 0 {
		return nil, fmt.Errorf("invalid parsed range limit")
	}
	br := bufio.NewReader(r)
	magic, _ := br.Peek(2)
	var reader io.Reader = br
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		reader = gz
	}

	// Buffer only a bounded amount of decompressed data. This also bounds
	// gzip expansion instead of letting a small response expand without limit.
	data, err := readLimited(reader, maxP2PBytes)
	if err != nil {
		return nil, err
	}
	l := New()
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	lineNumber := 0
	for sc.Scan() {
		lineNumber++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(l.ranges)+len(l.ranges6) >= maxRanges {
			return nil, fmt.Errorf("too many parsed IP ranges (maximum %d)", maxRanges)
		}
		if err := parseP2PLine(l, line); err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNumber, err)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	l.Finalize()
	return l, nil
}

// LoadFile loads a local file (plain or .gz).
func LoadFile(path string) (*List, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseP2P(f)
}

// secureDownloadURL validates a remote list URL. The built-in Bluetack
// constants predate HTTPS and are retained for configuration compatibility;
// only that known provider is upgraded to HTTPS. Other plaintext URLs are
// rejected rather than silently trusted.
func secureDownloadURL(rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid remote blocklist URL: %w", err)
	}
	if strings.EqualFold(parsed.Scheme, "http") && parsed.User == nil && parsed.Port() == "" &&
		strings.EqualFold(parsed.Hostname(), "list.iblocklist.com") {
		parsed.Scheme = "https"
	}
	if !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" {
		return nil, fmt.Errorf("remote blocklist URL must use HTTPS")
	}
	return parsed, nil
}

// downloadWithClient fetches an HTTPS URL without following redirects. The
// supplied client provides the transport and timeout; its redirect policy is
// deliberately replaced so a remote list cannot redirect to another protocol
// or origin.
func downloadWithClient(client *http.Client, rawURL string) (*List, error) {
	parsed, err := secureDownloadURL(rawURL)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{}
	}
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	if base, ok := transport.(*http.Transport); ok {
		// A cloned transport with keep-alives disabled makes Close close an
		// unread response connection instead of draining it for reuse.
		cloned := base.Clone()
		cloned.DisableKeepAlives = true
		transport = cloned
	}
	downloadClient := &http.Client{
		Transport: transport,
		Timeout:   client.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest(http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Close = true
	resp, err := downloadClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxDownloadBytes {
		return nil, fmt.Errorf("blocklist download exceeds %d bytes", maxDownloadBytes)
	}
	data, err := readLimited(resp.Body, maxDownloadBytes)
	if err != nil {
		return nil, err
	}
	return ParseP2P(bytes.NewReader(data))
}

// Download fetches an HTTPS URL, rejects redirects, bounds the response size,
// and parses it as P2P.
func Download(rawURL string) (*List, error) {
	client := &http.Client{Timeout: 60 * time.Second}
	return downloadWithClient(client, rawURL)
}

// Known Bluetack / iblocklist IDs (optional downloads). These values are kept
// for configuration compatibility; Download upgrades this known provider to
// HTTPS and rejects plaintext URLs for other hosts.
const (
	BluetackLevel1 = "http://list.iblocklist.com/?list=ydxerpxkpcfqjaybcssw&fileformat=p2p&archiveformat=gz"
	BluetackLevel2 = "http://list.iblocklist.com/?list=gyisgnzbhppbvsphucsw&fileformat=p2p&archiveformat=gz"
	BluetackLevel3 = "http://list.iblocklist.com/?list=uwnukjqktoggdknzrhgh&fileformat=p2p&archiveformat=gz"
)

// EmbeddedBogons returns non-routable ranges with loopback blocked.
// If allowPrivate is true, RFC1918 ranges are omitted for an air-gap/LAN configuration.
func EmbeddedBogons(allowPrivate bool) *List {
	return EmbeddedBogonsWithLoopback(allowPrivate, false)
}

// EmbeddedBogonsWithLoopback returns non-routable ranges with an optional
// loopback exception. If allowPrivate is true, RFC1918
// ranges are omitted. If allowLoopback is true, direct loopback clients are
// allowed for an explicit local test deployment; every other bogon remains
// enforced, and proxy authentication is unchanged.
func EmbeddedBogonsWithLoopback(allowPrivate, allowLoopback bool) *List {
	l := New()
	bogons := []struct{ start, end, name string }{
		{"0.0.0.0", "0.255.255.255", "This network"},
		{"100.64.0.0", "100.127.255.255", "CGNAT"},
		{"169.254.0.0", "169.254.255.255", "Link-local"},
		{"192.0.0.0", "192.0.0.255", "IETF Protocol"},
		{"192.0.2.0", "192.0.2.255", "TEST-NET-1"},
		{"198.18.0.0", "198.19.255.255", "Benchmark"},
		{"198.51.100.0", "198.51.100.255", "TEST-NET-2"},
		{"203.0.113.0", "203.0.113.255", "TEST-NET-3"},
		{"224.0.0.0", "239.255.255.255", "Multicast"},
		{"240.0.0.0", "255.255.255.255", "Reserved"},
	}
	if !allowLoopback {
		// Loopback stays closed by default. The exception is opt-in so a local
		// test server can accept direct clients without disabling other bogons.
		bogons = append(bogons, struct{ start, end, name string }{"127.0.0.0", "127.255.255.255", "Loopback"})
	}
	if !allowPrivate {
		bogons = append(bogons,
			struct{ start, end, name string }{"10.0.0.0", "10.255.255.255", "Private"},
			struct{ start, end, name string }{"172.16.0.0", "172.31.255.255", "Private"},
			struct{ start, end, name string }{"192.168.0.0", "192.168.255.255", "Private"},
		)
	}
	for _, b := range bogons {
		l.AddRange(net.ParseIP(b.start), net.ParseIP(b.end), b.name)
	}
	l.Finalize()
	return l
}

// Merge combines several lists without discarding IPv6 ranges.
func Merge(lists ...*List) *List {
	out := New()
	for _, l := range lists {
		if l == nil {
			continue
		}
		out.ranges = append(out.ranges, l.ranges...)
		out.ranges6 = append(out.ranges6, l.ranges6...)
	}
	out.Finalize()
	return out
}
