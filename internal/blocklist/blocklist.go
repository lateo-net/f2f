package blocklist

// Manages IP ranges that must be rejected.
// Embedded bogons (always on) + local PeerGuardian files + optional remote lists.

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// Range is an inclusive IPv4 range.
type Range struct {
	Start uint32
	End   uint32
	Name  string
}

type List struct {
	ranges  []Range
	ranges6 []*net.IPNet
}

// New returns an empty blocklist.
func New() *List {
	return &List{}
}

func ipToUint32(ip net.IP) uint32 {
	ip = ip.To4()
	if ip == nil {
		return 0
	}
	return uint32(ip[0])<<24 | uint32(ip[1])<<16 | uint32(ip[2])<<8 | uint32(ip[3])
}

// Contains supports both IPv4 and IPv6.
// Contains reports whether the IP (v4 or v6) is in the list.
func (l *List) Contains(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	if ip.To4() != nil {
		v := ipToUint32(ip)
		i := sort.Search(len(l.ranges), func(i int) bool {
			return l.ranges[i].End >= v
		})
		if i < len(l.ranges) && l.ranges[i].Start <= v && v <= l.ranges[i].End {
			return true
		}
		return false
	}
	// IPv6: simple exact or prefix match against stored ranges (extended)
	for _, r := range l.ranges6 {
		if r.Contains(ip) {
			return true
		}
	}
	return false
}

// AddRange adds an inclusive range.
func (l *List) AddRange(start, end net.IP, name string) {
	s := ipToUint32(start)
	e := ipToUint32(end)
	if s == 0 && e == 0 {
		return
	}
	if s > e {
		s, e = e, s
	}
	l.ranges = append(l.ranges, Range{Start: s, End: e, Name: name})
}

// AddIP adds a single IP (v4 or v6).
func (l *List) AddIP(ip net.IP, name string) {
	if ip.To4() != nil {
		l.AddRange(ip, ip, name)
		return
	}
	// store as /128
	l.ranges6 = append(l.ranges6, &net.IPNet{IP: ip, Mask: net.CIDRMask(128, 128)})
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
			if ones < 96 {
				return fmt.Errorf("IPv4-mapped IPv6 range %q extends outside the mapped address space", cidr)
			}
			ones -= 96
		} else if bits != 32 {
			return fmt.Errorf("unsupported address mask in %q", cidr)
		}
		start := network.IP.To4().Mask(net.CIDRMask(ones, 32))
		mask := net.CIDRMask(ones, 32)
		end := make(net.IP, net.IPv4len)
		for i := range end {
			end[i] = start[i] | ^mask[i]
		}
		l.AddRange(start, end, name)
		return nil
	}
	l.ranges6 = append(l.ranges6, network)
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

// Finalize sorts and optionally merges overlapping ranges.
func (l *List) Finalize() {
	sort.Slice(l.ranges, func(i, j int) bool {
		return l.ranges[i].Start < l.ranges[j].Start
	})
	// simple merge of overlapping
	if len(l.ranges) == 0 {
		return
	}
	merged := []Range{l.ranges[0]}
	for _, r := range l.ranges[1:] {
		last := &merged[len(merged)-1]
		if r.Start <= last.End+1 {
			if r.End > last.End {
				last.End = r.End
			}
			continue
		}
		merged = append(merged, r)
	}
	l.ranges = merged
	log.Printf("blocklist: %d ranges after merge", len(l.ranges))
}

// ParseP2P reads PeerGuardian text format (optionally gzipped).
// Lines: "Name:1.2.3.4-5.6.7.8" or comments starting with #
func ParseP2P(r io.Reader) (*List, error) {
	// try gzip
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

	l := New()
	sc := bufio.NewScanner(reader)
	// increase buffer for long lines
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 1024*1024)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// format: Name:start-end
		colon := strings.LastIndex(line, ":")
		if colon < 0 {
			continue
		}
		name := line[:colon]
		rest := line[colon+1:]
		parts := strings.Split(rest, "-")
		if len(parts) != 2 {
			continue
		}
		start := net.ParseIP(strings.TrimSpace(parts[0]))
		end := net.ParseIP(strings.TrimSpace(parts[1]))
		if start == nil || end == nil {
			continue
		}
		l.AddRange(start, end, name)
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

// Download fetches a URL (follows redirects) and parses it as P2P.
func Download(url string) (*List, error) {
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	return ParseP2P(resp.Body)
}

// Known Bluetack / iblocklist IDs (optional downloads)
const (
	BluetackLevel1 = "http://list.iblocklist.com/?list=ydxerpxkpcfqjaybcssw&fileformat=p2p&archiveformat=gz"
	BluetackLevel2 = "http://list.iblocklist.com/?list=gyisgnzbhppbvsphucsw&fileformat=p2p&archiveformat=gz"
	BluetackLevel3 = "http://list.iblocklist.com/?list=uwnukjqktoggdknzrhgh&fileformat=p2p&archiveformat=gz"
)

// EmbeddedBogons returns non-routable ranges.
// If allowPrivate is true (default for air-gap), RFC1918 ranges are omitted.
func EmbeddedBogons(allowPrivate bool) *List {
	l := New()
	bogons := []struct{ start, end, name string }{
		{"0.0.0.0", "0.255.255.255", "This network"},
		{"100.64.0.0", "100.127.255.255", "CGNAT"},
		{"127.0.0.0", "127.255.255.255", "Loopback"},
		{"169.254.0.0", "169.254.255.255", "Link-local"},
		{"192.0.0.0", "192.0.0.255", "IETF Protocol"},
		{"192.0.2.0", "192.0.2.255", "TEST-NET-1"},
		{"198.18.0.0", "198.19.255.255", "Benchmark"},
		{"198.51.100.0", "198.51.100.255", "TEST-NET-2"},
		{"203.0.113.0", "203.0.113.255", "TEST-NET-3"},
		{"224.0.0.0", "239.255.255.255", "Multicast"},
		{"240.0.0.0", "255.255.255.255", "Reserved"},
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

// Merge combines several lists.
func Merge(lists ...*List) *List {
	out := New()
	for _, l := range lists {
		if l == nil {
			continue
		}
		out.ranges = append(out.ranges, l.ranges...)
	}
	out.Finalize()
	return out
}
