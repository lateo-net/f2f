package main

import (
	"encoding/base64"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/session"
)

// TestLANAnnouncementRoundTrip checks that a signed local hint is accepted and
// that an unsigned or foreign packet is refused.
func TestLANAnnouncementRoundTrip(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{identity: id, config: Config{ListenAddr: "192.168.1.20:40000"}}
	packet, err := c.lanAnnouncement()
	if err != nil {
		t.Skipf("no local address to announce: %v", err)
	}
	src := &net.UDPAddr{IP: net.ParseIP("192.168.1.20"), Port: 50000}
	peerID, endpoints, ok := parseLANAnnouncement(packet, src)
	if !ok || peerID != id.ID || len(endpoints) == 0 {
		t.Fatalf("announcement rejected: ok=%v peer=%s endpoints=%v", ok, peerID, endpoints)
	}
	if len(endpoints) == 0 || endpoints[0] != "192.168.1.20:40000" {
		t.Fatalf("announced IPv4 endpoint missing: %v", endpoints)
	}

	bad := append([]byte(nil), packet...)
	bad[len(bad)-1] ^= 0x01
	if _, _, ok := parseLANAnnouncement(bad, src); ok {
		t.Fatal("tampered announcement was accepted")
	}
	if _, _, ok := parseLANAnnouncement(packet, &net.UDPAddr{IP: net.ParseIP("203.0.113.9"), Port: 50000}); ok {
		// A public source is refused by noteLANPacket, but parse itself only
		// checks the signature. The source check is covered below.
	}
	client := &Client{lanRates: map[string]lanSourceRate{}}
	if client.allowLANSource(net.ParseIP("203.0.113.9")) {
		t.Fatal("public discovery source was accepted")
	}
	if !client.allowLANSource(net.ParseIP("192.168.1.44")) {
		t.Fatal("private discovery source was refused")
	}
}

// TestLANAnnouncementIgnoresForeignKey checks that the peer id must match the key.
func TestLANAnnouncementIgnoresForeignKey(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	port := 40000
	endpoints := []string{"192.168.1.20:40000"}
	pub := base64.StdEncoding.EncodeToString(id.PublicKey)
	ts := time.Now().Unix()
	sig := other.Sign(lanScope, id.ID, ts, lanPayload(port, endpoints, pub))
	packet := lanMagic + "\n" + id.ID + "\n" + pub + "\n" + strconv.Itoa(port) + "\n" +
		strconv.FormatInt(ts, 10) + "\n" + endpoints[0] + "\n" + base64.StdEncoding.EncodeToString(sig)
	src := &net.UDPAddr{IP: net.ParseIP("192.168.1.20"), Port: 9}
	if _, _, ok := parseLANAnnouncement([]byte(packet), src); ok {
		t.Fatal("announcement signed by another key was accepted")
	}
}

// TestLANDialIgnoresUnmatchedSource checks that a replay from another local
// address does not become a dial target.
func TestLANDialIgnoresUnmatchedSource(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{identity: id, config: Config{ListenAddr: "192.168.1.20:40000"}}
	packet, err := c.lanAnnouncement()
	if err != nil {
		t.Fatal(err)
	}
	_, endpoints, ok := parseLANAnnouncement(packet, &net.UDPAddr{IP: net.ParseIP("192.168.1.99"), Port: 50000})
	if !ok {
		t.Fatal("signed announcement was rejected")
	}
	if hasEndpoint(endpoints, "192.168.1.99:40000") {
		t.Fatalf("unmatched source was dialed: %v", endpoints)
	}
}

// TestLANListenEndpointsFollowFamily checks IPv4-only and dual-stack announcements.
func TestLANListenEndpointsFollowFamily(t *testing.T) {
	addrs := []net.Addr{ipNetForTest("192.168.1.20"), ipNetForTest("fd00::20")}
	noZone := func(netip.Addr) (string, bool) { return "", false }
	dual := lanListenEndpointsFrom("[::]:40000", addrs, noZone)
	if len(dual) < 2 || dual[0] != "192.168.1.20:40000" {
		t.Fatalf("dual-stack announcement = %v", dual)
	}
	v4 := lanListenEndpointsFrom("0.0.0.0:40000", addrs, noZone)
	if len(v4) != 1 || v4[0] != "192.168.1.20:40000" {
		t.Fatalf("IPv4 announcement = %v", v4)
	}
	specific := lanListenEndpointsFrom("192.168.1.20:40000", addrs, noZone)
	if len(specific) != 1 || specific[0] != "192.168.1.20:40000" {
		t.Fatalf("specific announcement = %v", specific)
	}
}

// TestListenPeerTCPAcceptsIPv4 checks that the mixed listener still accepts IPv4.
func TestListenPeerTCPAcceptsIPv4(t *testing.T) {
	ln, err := listenPeerTCP("0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), time.Second)
	if err != nil {
		t.Fatalf("IPv4 dial to mixed listener: %v", err)
	}
	_ = conn.Close()
}

// TestLANSourceRateExpires checks that an idle discovery source stops occupying the table.
func TestLANSourceRateExpires(t *testing.T) {
	c := &Client{lanRates: map[string]lanSourceRate{
		"192.168.1.44": {window: time.Now().Add(-lanPeerTTL), count: lanBurst},
	}}
	if !c.allowLANSource(net.ParseIP("192.168.1.45")) {
		t.Fatal("expired source table refused a new local sender")
	}
	if _, kept := c.lanRates["192.168.1.44"]; kept {
		t.Fatal("idle discovery source was kept")
	}
}

// TestOrderedDialEndpointsPrefersLANIPv4 checks the mixed dial order.
func TestOrderedDialEndpointsPrefersLANIPv4(t *testing.T) {
	peer := PeerView{
		Endpoint:       "[2001:db8::20]:40000",
		PublicEndpoint: "203.0.113.10:40001",
	}
	got := orderedDialEndpoints([]string{"[fd00::20]:40000", "192.168.1.20:40000"}, peer)
	if len(got) < 2 || got[0] != "192.168.1.20:40000" {
		t.Fatalf("dial order = %v", got)
	}
}

// TestRetainRecentPeersKeepsOneMiss checks that one omitted server list does
// not drop a live direct session, and that the second omission does.
func TestRetainRecentPeersKeepsOneMiss(t *testing.T) {
	const community = "community"
	const peer = "peer"
	c := &Client{
		peers:         map[string][]PeerView{community: {{PeerID: peer, Endpoint: "192.168.1.20:40000"}}},
		conns:         map[string]*session.SecureConn{peer: {}},
		linkCommunity: map[string]string{peer: community},
		peerMiss:      map[string]map[string]int{},
	}
	kept := c.retainRecentPeersLocked(community, nil)
	if len(kept) != 1 || kept[0].PeerID != peer {
		t.Fatalf("first miss dropped the peer: %v", kept)
	}
	c.peers[community] = kept
	dropped := c.retainRecentPeersLocked(community, nil)
	if len(dropped) != 0 {
		t.Fatalf("second miss kept the peer: %v", dropped)
	}
}

// hasEndpoint reports whether endpoints contains want.
func hasEndpoint(endpoints []string, want string) bool {
	for _, endpoint := range endpoints {
		if endpoint == want {
			return true
		}
	}
	return false
}
