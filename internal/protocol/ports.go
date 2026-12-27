package protocol

import (
	"crypto/rand"
	"encoding/binary"
	"net"
	"sort"
	"strconv"
	"strings"
)

// MaxPortRanges is how many client port entries the server keeps.
// Extra entries are ignored so one configuration line cannot grow without bound.
const MaxPortRanges = 16

// bindSampleLimit is how many ports a large union tries before giving up.
// Scanning every port of a wide range would stall startup.
const bindSampleLimit = 32

// exhaustiveBindLimit is the union size at or below which every port is tried.
const exhaustiveBindLimit = 64

// MinClientPort is the lowest TCP port that may be assigned to a client peer.
// Port 1024 and below are reserved and must never be allocated to a peer.
const MinClientPort = 1025

// MaxClientPort is the highest TCP port that may be assigned to a client peer.
const MaxClientPort = 65535

// ValidClientPort reports whether port can be assigned to a client peer.
func ValidClientPort(port int) bool {
	return port >= MinClientPort && port <= MaxClientPort
}

// PortRange is an inclusive TCP port interval.
type PortRange struct {
	Lo int
	Hi int
}

// normalizeClientPortRange clips a range to the client port policy. A range
// entirely below MinClientPort is invalid; a range crossing the boundary keeps
// only its usable portion.
func normalizeClientPortRange(r PortRange) (PortRange, bool) {
	if r.Lo < MinClientPort {
		r.Lo = MinClientPort
	}
	if r.Hi > MaxClientPort {
		r.Hi = MaxClientPort
	}
	if r.Hi < r.Lo || r.Hi < MinClientPort || r.Lo > MaxClientPort {
		return PortRange{}, false
	}
	return r, true
}

// PortRanges is a merged, sorted list of allowed client ports.
// An empty list means every port allowed by the client port policy.
type PortRanges []PortRange

// ParsePortRanges reads administrator entries such as "40000-41000" or "443".
// Each input bound is inclusive and must be between 1 and 65535; resulting
// ranges are clipped to the client port policy.
// Invalid entries, and entries past MaxPortRanges, are returned in skipped.
// Overlaps and neighbors are merged so a later choice is uniform over ports.
func ParsePortRanges(entries []string) (PortRanges, []string) {
	var raw []PortRange
	var skipped []string
	kept := 0
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			skipped = append(skipped, entry)
			continue
		}
		if kept >= MaxPortRanges {
			skipped = append(skipped, entry)
			continue
		}
		r, ok := parsePortEntry(entry)
		if !ok {
			skipped = append(skipped, entry)
			continue
		}
		raw = append(raw, r)
		kept++
	}
	return mergePortRanges(raw), skipped
}

// parsePortEntry accepts "port" or "low-high".
func parsePortEntry(entry string) (PortRange, bool) {
	loText, hiText, dashed := strings.Cut(entry, "-")
	lo, err := strconv.Atoi(strings.TrimSpace(loText))
	if err != nil || lo < 1 || lo > 65535 {
		return PortRange{}, false
	}
	if !dashed {
		return normalizeClientPortRange(PortRange{Lo: lo, Hi: lo})
	}
	if strings.Contains(hiText, "-") {
		return PortRange{}, false
	}
	hi, err := strconv.Atoi(strings.TrimSpace(hiText))
	if err != nil || hi < 1 || hi > 65535 || hi < lo {
		return PortRange{}, false
	}
	return normalizeClientPortRange(PortRange{Lo: lo, Hi: hi})
}

// RangesFromPairs reads the client_ports value published by GET /v1/info.
// A pair that is not two ports in order is dropped. At most MaxPortRanges pairs are read.
func RangesFromPairs(pairs [][]int) PortRanges {
	var raw []PortRange
	for i, pair := range pairs {
		if i >= MaxPortRanges {
			break
		}
		if len(pair) != 2 {
			continue
		}
		lo, hi := pair[0], pair[1]
		if lo < 1 || hi > 65535 || hi < lo {
			continue
		}
		r, ok := normalizeClientPortRange(PortRange{Lo: lo, Hi: hi})
		if !ok {
			continue
		}
		raw = append(raw, r)
	}
	return mergePortRanges(raw)
}

// mergePortRanges sorts intervals and joins those that overlap or touch.
func mergePortRanges(in []PortRange) PortRanges {
	if len(in) == 0 {
		return nil
	}
	normalized := make([]PortRange, 0, len(in))
	for _, r := range in {
		r, ok := normalizeClientPortRange(r)
		if !ok {
			continue
		}
		normalized = append(normalized, r)
	}
	if len(normalized) == 0 {
		return nil
	}
	in = normalized
	sort.Slice(in, func(i, j int) bool {
		if in[i].Lo == in[j].Lo {
			return in[i].Hi < in[j].Hi
		}
		return in[i].Lo < in[j].Lo
	})
	out := PortRanges{in[0]}
	for _, r := range in[1:] {
		last := &out[len(out)-1]
		if r.Lo <= last.Hi+1 {
			if r.Hi > last.Hi {
				last.Hi = r.Hi
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// Pairs returns the merged ranges as [low, high] pairs for JSON.
func (rs PortRanges) Pairs() [][2]int {
	out := make([][2]int, 0, len(rs))
	for _, r := range rs {
		r, ok := normalizeClientPortRange(r)
		if !ok {
			continue
		}
		out = append(out, [2]int{r.Lo, r.Hi})
	}
	return out
}

// Contains reports whether port is inside the union.
// An empty union allows every port allowed by the client port policy.
func (rs PortRanges) Contains(port int) bool {
	if !ValidClientPort(port) {
		return false
	}
	if len(rs) == 0 {
		return true
	}
	for _, r := range rs {
		if port >= r.Lo && port <= r.Hi {
			return true
		}
	}
	return false
}

// Size is the number of ports in the merged union.
func (rs PortRanges) Size() int {
	n := 0
	for _, r := range rs {
		r, ok := normalizeClientPortRange(r)
		if !ok {
			continue
		}
		n += r.Hi - r.Lo + 1
	}
	return n
}

// endpointPort extracts a numeric port from a host:port endpoint.
func endpointPort(endpoint string) (int, bool) {
	_, portText, err := net.SplitHostPort(endpoint)
	if err != nil {
		return 0, false
	}
	port, err := strconv.Atoi(strings.TrimSpace(portText))
	if err != nil {
		// An invalid port field is still a port field. Returning it as present
		// makes EndpointAllowed reject it through ValidClientPort.
		return 0, true
	}
	return port, true
}

// EndpointAllowed reports whether a presence endpoint may be stored.
// Protocol delimiters and control characters are always refused. With no
// ranges, any other endpoint string is accepted, including one that is not
// host:port, but a recognizable port below MinClientPort is always refused.
// With ranges, the endpoint must be host:port or [ipv6]:port and the port must
// be inside the union.
func (rs PortRanges) EndpointAllowed(endpoint string) bool {
	if !ValidPresenceEndpoint(endpoint) {
		return false
	}
	port, hasPort := endpointPort(endpoint)
	if hasPort && !ValidClientPort(port) {
		return false
	}
	if len(rs) == 0 {
		if numeric, err := strconv.Atoi(strings.TrimSpace(endpoint)); err == nil && !ValidClientPort(numeric) {
			return false
		}
		return true
	}
	if !hasPort {
		return false
	}
	return rs.Contains(port)
}

// FormatPortRanges is the startup-log form: "any", or "40000-41000, 42000".
func FormatPortRanges(rs PortRanges) string {
	if len(rs) == 0 {
		return "any"
	}
	parts := make([]string, 0, len(rs))
	for _, r := range rs {
		r, ok := normalizeClientPortRange(r)
		if !ok {
			continue
		}
		if r.Lo == r.Hi {
			parts = append(parts, strconv.Itoa(r.Lo))
			continue
		}
		parts = append(parts, strconv.Itoa(r.Lo)+"-"+strconv.Itoa(r.Hi))
	}
	return strings.Join(parts, ", ")
}

// BindOrder lists ports to try when opening the peer listener.
// prefer is tried first when it is inside the union.
// A union of at most 64 ports is tried in full, in random order.
// A larger union tries prefer, then up to 32 random ports.
func (rs PortRanges) BindOrder(prefer int) []int {
	if len(rs) == 0 || rs.Size() == 0 {
		return nil
	}
	if rs.Size() <= exhaustiveBindLimit {
		all := rs.allPorts()
		shufflePorts(all)
		return preferFirst(all, prefer, rs.Contains(prefer))
	}
	out := make([]int, 0, bindSampleLimit+1)
	seen := map[int]bool{}
	if rs.Contains(prefer) {
		out = append(out, prefer)
		seen[prefer] = true
	}
	// A few extra draws cover the case where a sample repeats a port already chosen.
	for draw := 0; draw < bindSampleLimit*4 && len(out) < bindSampleLimit+boolInt(rs.Contains(prefer)); draw++ {
		port, ok := rs.Pick()
		if !ok || seen[port] {
			continue
		}
		seen[port] = true
		out = append(out, port)
	}
	return out
}

// Pick returns one port chosen uniformly from the union.
func (rs PortRanges) Pick() (int, bool) {
	n := rs.Size()
	if n <= 0 {
		return 0, false
	}
	off, ok := randIndex(n)
	if !ok {
		return 0, false
	}
	for _, r := range rs {
		r, ok := normalizeClientPortRange(r)
		if !ok {
			continue
		}
		width := r.Hi - r.Lo + 1
		if off < width {
			return r.Lo + off, true
		}
		off -= width
	}
	return 0, false
}

// allPorts expands a small union. The caller must keep Size at or below exhaustiveBindLimit.
func (rs PortRanges) allPorts() []int {
	out := make([]int, 0, rs.Size())
	for _, r := range rs {
		r, ok := normalizeClientPortRange(r)
		if !ok {
			continue
		}
		for p := r.Lo; p <= r.Hi; p++ {
			out = append(out, p)
		}
	}
	return out
}

// preferFirst moves prefer to the front when it is already in the list.
func preferFirst(ports []int, prefer int, keep bool) []int {
	if !keep {
		return ports
	}
	for i, p := range ports {
		if p == prefer {
			ports[0], ports[i] = ports[i], ports[0]
			return ports
		}
	}
	return ports
}

// shufflePorts randomizes a short candidate list with crypto/rand.
func shufflePorts(ports []int) {
	for i := len(ports) - 1; i > 0; i-- {
		j, ok := randIndex(i + 1)
		if !ok {
			return
		}
		ports[i], ports[j] = ports[j], ports[i]
	}
}

// randIndex returns a uniform value in [0, n).
func randIndex(n int) (int, bool) {
	if n <= 0 {
		return 0, false
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return 0, false
	}
	return int(binary.BigEndian.Uint64(buf[:]) % uint64(n)), true
}

// boolInt is 1 when v is true and 0 otherwise.
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
