package protocol

import "testing"

// TestParsePortRangesMergesAndSkips checks inclusive bounds, a single port,
// overlaps, the entry cap, and values the administrator cannot use.
func TestParsePortRangesMergesAndSkips(t *testing.T) {
	got, skipped := ParsePortRanges([]string{"40010-40020", "40000-40010", "42000", "0", "9-3", "70000", "abc"})
	if FormatPortRanges(got) != "40000-40020, 42000" {
		t.Fatalf("merged %s", FormatPortRanges(got))
	}
	if len(skipped) != 4 {
		t.Fatalf("skipped %v", skipped)
	}
	if !got.Contains(40000) || !got.Contains(42000) || got.Contains(40021) {
		t.Fatal("membership")
	}
	if !got.EndpointAllowed("127.0.0.1:40005") || !got.EndpointAllowed("[::1]:42000") {
		t.Fatal("allowed endpoint")
	}
	if got.EndpointAllowed("127.0.0.1:9") || got.EndpointAllowed("not-a-host-port") {
		t.Fatal("refused endpoint")
	}
	var many []string
	for i := 0; i < MaxPortRanges+2; i++ {
		many = append(many, "41000")
	}
	_, skipped = ParsePortRanges(many)
	if len(skipped) != 2 {
		t.Fatalf("cap skipped %d", len(skipped))
	}
}

// TestEmptyPortRangesAllowOnlyValidClientPorts keeps the historical presence
// check for non-endpoint strings while enforcing the client port minimum.
func TestEmptyPortRangesAllowOnlyValidClientPorts(t *testing.T) {
	var rs PortRanges
	if !rs.EndpointAllowed("127.0.0.1:40000") || !rs.EndpointAllowed("whatever") {
		t.Fatal("valid endpoint refused")
	}
	for _, endpoint := range []string{"127.0.0.1:80", "127.0.0.1:1024", "127.0.0.1: 80", "127.0.0.1:abc", "80", "1024"} {
		if rs.EndpointAllowed(endpoint) {
			t.Fatalf("low port endpoint %q accepted", endpoint)
		}
	}
	if !rs.EndpointAllowed("127.0.0.1:1025") {
		t.Fatal("minimum port refused")
	}
	if rs.EndpointAllowed("host|other") || rs.EndpointAllowed("host\nother") {
		t.Fatal("unsafe endpoint accepted")
	}
	if FormatPortRanges(rs) != "any" {
		t.Fatal(FormatPortRanges(rs))
	}
}

// TestBindOrderPrefersTheSavedPort checks that a port already inside the
// union is tried first, and that every candidate stays inside the union.
func TestBindOrderPrefersTheSavedPort(t *testing.T) {
	rs, _ := ParsePortRanges([]string{"41000-41004"})
	order := rs.BindOrder(41002)
	if len(order) != 5 || order[0] != 41002 {
		t.Fatalf("order %v", order)
	}
	seen := map[int]bool{}
	for _, p := range order {
		if !rs.Contains(p) || seen[p] {
			t.Fatalf("bad candidate %d in %v", p, order)
		}
		seen[p] = true
	}
	wide, _ := ParsePortRanges([]string{"10000-20000"})
	sample := wide.BindOrder(15000)
	if len(sample) == 0 || sample[0] != 15000 || len(sample) > bindSampleLimit+1 {
		t.Fatalf("sample %v", sample)
	}
	for _, p := range sample {
		if !wide.Contains(p) {
			t.Fatalf("sample port %d", p)
		}
	}
}

// TestRangesFromPairsDropsBadInfo checks the public JSON form.
func TestRangesFromPairsDropsBadInfo(t *testing.T) {
	got := RangesFromPairs([][]int{{40000, 40002}, {1}, {9, 3}, {40002, 40004}})
	if FormatPortRanges(got) != "40000-40004" {
		t.Fatalf("pairs %s", FormatPortRanges(got))
	}
}

// TestClientPortMinimum checks that low ports cannot be parsed, contained,
// picked, or advertised, while a range crossing the boundary is clipped.
func TestClientPortMinimum(t *testing.T) {
	if !ValidClientPort(1025) || ValidClientPort(1024) || ValidClientPort(0) || ValidClientPort(65536) {
		t.Fatal("client port validity bounds are wrong")
	}
	got, skipped := ParsePortRanges([]string{"80", "1024", "1024-1025", "1000-2000"})
	if len(skipped) != 2 || FormatPortRanges(got) != "1025-2000" {
		t.Fatalf("ranges=%s skipped=%v", FormatPortRanges(got), skipped)
	}
	if got.Contains(1024) || !got.Contains(1025) {
		t.Fatal("minimum port membership is wrong")
	}

	direct := PortRanges{{Lo: 80, Hi: 1025}}
	if direct.Contains(80) || !direct.Contains(1025) {
		t.Fatal("direct range bypassed the minimum")
	}
	if order := direct.BindOrder(80); len(order) != 1 || order[0] != 1025 {
		t.Fatalf("bind order %v", order)
	}
	if _, ok := (PortRanges{{Lo: 80, Hi: 90}}).Pick(); ok {
		t.Fatal("a range entirely below the minimum produced a port")
	}
}
