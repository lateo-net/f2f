package main

import (
	"encoding/base64"
	"fmt"
	"log"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"f2f/internal/client"
	"f2f/internal/protocol"
)

const (
	// lanDiscoveryPort is the UDP port used only on the local network.
	// It is separate from the TCP peer port and from the local web UI.
	lanDiscoveryPort = 37888
	// lanAnnounceEvery is how often this client repeats its signed LAN announcement.
	lanAnnounceEvery = 8 * time.Second
	// lanPeerTTL is how long a LAN hint stays usable without a new announcement.
	lanPeerTTL = 32 * time.Second
	// lanMaxPacket bounds one discovery datagram.
	lanMaxPacket = 1024
	// lanMaxPeers bounds the local hint table.
	lanMaxPeers = 64
	// lanMaxAddrs bounds the addresses kept for one peer.
	lanMaxAddrs = 8
	// lanMaxSources bounds the per-source receive counters.
	lanMaxSources = 64
	// lanBurst is how many datagrams one source may send in lanAnnounceEvery.
	lanBurst = 8
	// lanScope is the signature label. It is not a community id, and the
	// community secret is never placed in a LAN announcement.
	lanScope = "f2f-lan"
	// lanMagic identifies a version 1 LAN announcement.
	lanMagic = "F2FLAN1"
)

// lanHint is one peer seen on the local network. It is a reachability hint,
// never an admission record: a new direct session still needs the server list.
type lanHint struct {
	endpoints []string
	seen      time.Time
}

// lanSourceRate counts recent datagrams from one source address.
type lanSourceRate struct {
	window time.Time
	count  int
}

// lanDiscoveryLoop announces this client on the LAN and records signed hints
// from other clients. A bind failure leaves discovery off; server endpoints
// still work.
func (c *Client) lanDiscoveryLoop() {
	defer recoverP2P("lan discovery")
	readers := listenLANReaders()
	if len(readers) == 0 {
		log.Printf("LAN discovery unavailable")
		return
	}
	for _, conn := range readers {
		defer conn.Close()
		go c.readLAN(conn)
	}
	c.announceLAN()
	tick := time.NewTicker(lanAnnounceEvery)
	defer tick.Stop()
	for range tick.C {
		c.announceLAN()
	}
}

// listenLANReaders opens one multicast socket per usable interface and family.
// The standard library joins the group in ListenMulticastUDP.
func listenLANReaders() []*net.UDPConn {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []*net.UDPConn
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagMulticast == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		for _, network := range []string{"udp4", "udp6"} {
			group := lanGroup(network)
			conn, err := net.ListenMulticastUDP(network, &iface, group)
			if err != nil {
				continue
			}
			out = append(out, conn)
		}
	}
	return out
}

// lanGroup returns the multicast group for one UDP family.
func lanGroup(network string) *net.UDPAddr {
	if network == "udp6" {
		return &net.UDPAddr{IP: net.ParseIP("ff02::f2f0"), Port: lanDiscoveryPort}
	}
	return &net.UDPAddr{IP: net.ParseIP("239.255.70.70"), Port: lanDiscoveryPort}
}

// announceLAN sends one signed hint on each usable local interface.
// IPv6 link-local multicast needs the interface zone, so each family is sent
// from an address of that interface. A blocked family is skipped.
func (c *Client) announceLAN() {
	packet, err := c.lanAnnouncement()
	if err != nil || len(packet) == 0 {
		return
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagMulticast == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		var v4, v6 net.IP
		for _, candidate := range addrs {
			ip, ok := ipFromNetAddr(candidate)
			if !ok {
				continue
			}
			ip = ip.Unmap().WithZone("")
			if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
				continue
			}
			if ip.Is4() && v4 == nil {
				v4 = net.IP(ip.AsSlice())
			}
			if ip.Is6() && v6 == nil {
				v6 = net.IP(ip.AsSlice())
			}
		}
		if v4 != nil {
			writeLANPacket("udp4", v4, lanGroup("udp4"), packet)
		}
		if v6 != nil {
			group := lanGroup("udp6")
			group.Zone = iface.Name
			writeLANPacket("udp6", v6, group, packet)
		}
	}
}

// writeLANPacket sends one discovery datagram from a local interface address.
// The default multicast hop limit keeps the packet on the local network.
func writeLANPacket(network string, local net.IP, group *net.UDPAddr, packet []byte) {
	if group == nil || len(packet) == 0 {
		return
	}
	conn, err := net.ListenUDP(network, &net.UDPAddr{IP: local, Port: 0})
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = conn.WriteToUDP(packet, group)
}

// lanAnnouncement builds the signed datagram for the current listen port.
// The payload names the peer and its local addresses. It carries no community
// secret and no community identifier.
func (c *Client) lanAnnouncement() ([]byte, error) {
	c.mu.RLock()
	listen := c.config.ListenAddr
	id := c.identity
	c.mu.RUnlock()
	if id == nil {
		return nil, fmt.Errorf("peer identity is required")
	}
	_, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portText)
	if err != nil || !protocol.ValidClientPort(port) {
		return nil, fmt.Errorf("invalid listen port")
	}
	endpoints := lanListenEndpoints(listen)
	if len(endpoints) == 0 {
		return nil, fmt.Errorf("no local address")
	}
	ts := time.Now().Unix()
	pub := base64.StdEncoding.EncodeToString(id.PublicKey)
	payload := lanPayload(port, endpoints, pub)
	sig := id.Sign(lanScope, id.ID, ts, payload)
	packet := strings.Join([]string{
		lanMagic,
		id.ID,
		pub,
		strconv.Itoa(port),
		strconv.FormatInt(ts, 10),
		strings.Join(endpoints, ","),
		base64.StdEncoding.EncodeToString(sig),
	}, "\n")
	if len(packet) > lanMaxPacket {
		return nil, fmt.Errorf("lan announcement too large")
	}
	return []byte(packet), nil
}

// lanPayload is the byte string covered by the LAN signature.
func lanPayload(port int, endpoints []string, pub string) []byte {
	return []byte(strconv.Itoa(port) + "|" + strings.Join(endpoints, ",") + "|" + pub)
}

// readLAN receives discovery datagrams until the socket closes.
func (c *Client) readLAN(conn *net.UDPConn) {
	defer recoverP2P("lan read")
	buf := make([]byte, lanMaxPacket+1)
	for {
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n <= 0 || n > lanMaxPacket || src == nil {
			continue
		}
		c.noteLANPacket(buf[:n], src)
	}
}

// noteLANPacket stores one verified LAN hint. Unsigned packets, foreign keys,
// and sources outside the local network are ignored.
func (c *Client) noteLANPacket(packet []byte, src *net.UDPAddr) {
	if src == nil || !c.allowLANSource(src.IP) {
		return
	}
	peerID, endpoints, ok := parseLANAnnouncement(packet, src)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.identity != nil && peerID == c.identity.ID {
		return
	}
	if c.lanPeers == nil {
		c.lanPeers = make(map[string]lanHint)
	}
	c.expireLANLocked(time.Now())
	if _, exists := c.lanPeers[peerID]; !exists && len(c.lanPeers) >= lanMaxPeers {
		return
	}
	if len(endpoints) == 0 {
		return
	}
	c.lanPeers[peerID] = lanHint{endpoints: endpoints, seen: time.Now()}
}

// allowLANSource rate-limits discovery datagrams and accepts only a local source.
func (c *Client) allowLANSource(ip net.IP) bool {
	if !localLANIP(ip) {
		return false
	}
	key := ip.String()
	now := time.Now()
	c.lanMu.Lock()
	defer c.lanMu.Unlock()
	if c.lanRates == nil {
		c.lanRates = make(map[string]lanSourceRate)
	}
	c.expireLANRatesLocked(now)
	rate := c.lanRates[key]
	if rate.window.IsZero() || now.Sub(rate.window) >= lanAnnounceEvery {
		rate = lanSourceRate{window: now}
	}
	if rate.count >= lanBurst {
		c.lanRates[key] = rate
		return false
	}
	rate.count++
	if _, exists := c.lanRates[key]; !exists && len(c.lanRates) >= lanMaxSources {
		return false
	}
	c.lanRates[key] = rate
	return true
}

// expireLANRatesLocked drops discovery counters that have been idle for one
// hint lifetime. The caller holds c.lanMu.
func (c *Client) expireLANRatesLocked(now time.Time) {
	for key, rate := range c.lanRates {
		if now.Sub(rate.window) >= lanPeerTTL {
			delete(c.lanRates, key)
		}
	}
}

// parseLANAnnouncement checks the signature and returns dial addresses.
// The UDP source is kept first when it matches the announced family order:
// an IPv4 source is tried before any announced IPv6 address.
func parseLANAnnouncement(packet []byte, src *net.UDPAddr) (string, []string, bool) {
	lines := strings.Split(string(packet), "\n")
	if len(lines) != 7 || lines[0] != lanMagic {
		return "", nil, false
	}
	peerID, pubB64, portText, tsText, addrText, sigB64 := lines[1], lines[2], lines[3], lines[4], lines[5], lines[6]
	if !protocol.ValidPeerIDHash(peerID) {
		return "", nil, false
	}
	pub, err := client.VerifyPeerKey(peerID, pubB64)
	if err != nil {
		return "", nil, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || !protocol.ValidClientPort(port) {
		return "", nil, false
	}
	ts, err := strconv.ParseInt(tsText, 10, 64)
	if err != nil {
		return "", nil, false
	}
	// The signature covers the announced text as sent. Filtering happens after
	// verification so a dropped address cannot change the signed payload.
	announced := strings.Split(addrText, ",")
	if addrText == "" || len(announced) == 0 || len(announced) > lanMaxAddrs {
		return "", nil, false
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return "", nil, false
	}
	if !protocol.Verify(pub, lanScope, peerID, ts, lanPayload(port, announced, pubB64), sig) {
		return "", nil, false
	}
	endpoints := lanDialEndpoints(src, port, splitLANEndpoints(addrText, port))
	if len(endpoints) == 0 {
		return "", nil, false
	}
	return peerID, endpoints, true
}

// splitLANEndpoints keeps announced host:port values that use the signed port
// and a local address. Anything else is dropped.
func splitLANEndpoints(text string, port int) []string {
	if text == "" || len(text) > lanMaxPacket {
		return nil
	}
	parts := strings.Split(text, ",")
	if len(parts) > lanMaxAddrs {
		return nil
	}
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		host, portText, err := net.SplitHostPort(part)
		if err != nil || portText != strconv.Itoa(port) {
			return nil
		}
		ip, err := netip.ParseAddr(host)
		if err != nil || !localLANAddr(ip) {
			continue
		}
		endpoint := net.JoinHostPort(ip.WithZone("").String(), portText)
		if seen[endpoint] {
			continue
		}
		seen[endpoint] = true
		out = append(out, endpoint)
	}
	return out
}

// lanDialEndpoints keeps the signed addresses and adds the packet source only
// when that source is link-local or matches a signed address. A replay sent
// from another local machine therefore cannot become the first dial target.
func lanDialEndpoints(src *net.UDPAddr, port int, announced []string) []string {
	ordered := append([]string(nil), announced...)
	if src != nil {
		if addr, ok := netip.AddrFromSlice(src.IP); ok {
			addr = addr.Unmap().WithZone("")
			if localLANAddr(addr) && (addr.IsLinkLocalUnicast() || announcedContainsAddr(announced, addr)) {
				ordered = append([]string{net.JoinHostPort(addr.String(), strconv.Itoa(port))}, ordered...)
			}
		}
	}
	return preferIPv4Endpoints(ordered)
}

// announcedContainsAddr reports whether endpoints includes ip.
func announcedContainsAddr(endpoints []string, ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	for _, endpoint := range endpoints {
		host, _, err := net.SplitHostPort(endpoint)
		if err != nil {
			continue
		}
		got, err := netip.ParseAddr(strings.Trim(host, "[]"))
		if err == nil && got.Unmap().WithZone("") == ip {
			return true
		}
	}
	return false
}

// preferIPv4Endpoints keeps dial order stable while moving IPv4 ahead of IPv6.
func preferIPv4Endpoints(endpoints []string) []string {
	var v4, v6 []string
	seen := map[string]bool{}
	for _, endpoint := range endpoints {
		if endpoint == "" || seen[endpoint] {
			continue
		}
		seen[endpoint] = true
		host, _, err := net.SplitHostPort(endpoint)
		if err != nil {
			v6 = append(v6, endpoint)
			continue
		}
		ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
		if err == nil && ip.Unmap().Is4() {
			v4 = append(v4, endpoint)
			continue
		}
		v6 = append(v6, endpoint)
	}
	return append(v4, v6...)
}

// localLANIP reports whether ip may be used as a LAN discovery source.
func localLANIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	return localLANAddr(addr)
}

// localLANAddr accepts private, unique-local, link-local, and addresses that
// belong to a directly connected subnet. A public address from elsewhere is refused.
func localLANAddr(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if !ip.IsValid() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return true
	}
	return onLocalSubnet(ip)
}

// onLocalSubnet reports whether ip is inside a prefix assigned to this host.
func onLocalSubnet(ip netip.Addr) bool {
	ifaces, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, candidate := range ifaces {
		network, ok := candidate.(*net.IPNet)
		if !ok || network.IP == nil || network.Mask == nil {
			continue
		}
		if network.Contains(net.IP(ip.AsSlice())) {
			return true
		}
	}
	return false
}

// lanEndpointsLocked returns fresh LAN hints for a peer. The caller holds c.mu.
// The result is empty when the hint is missing or older than lanPeerTTL.
func (c *Client) lanEndpointsLocked(peerID string) []string {
	hint, ok := c.lanPeers[peerID]
	if !ok || time.Since(hint.seen) > lanPeerTTL {
		return nil
	}
	return append([]string(nil), hint.endpoints...)
}

// expireLANLocked drops stale hints. The caller holds c.mu.
func (c *Client) expireLANLocked(now time.Time) {
	for id, hint := range c.lanPeers {
		if now.Sub(hint.seen) > lanPeerTTL {
			delete(c.lanPeers, id)
		}
	}
}

// peerDialEndpoints returns LAN hints first, then the server and cache endpoints.
// LAN hints never authorize the dial by themselves; callers still require admission.
func (c *Client) peerDialEndpoints(peer PeerView) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.peerDialEndpointsLocked(peer)
}

// peerDialEndpointsLocked is peerDialEndpoints for a caller that already holds c.mu.
func (c *Client) peerDialEndpointsLocked(peer PeerView) []string {
	return orderedDialEndpoints(c.lanEndpointsLocked(peer.PeerID), peer)
}

// orderedDialEndpoints places local hints before the endpoints published by the server.
func orderedDialEndpoints(lan []string, peer PeerView) []string {
	merged := append([]string(nil), lan...)
	merged = append(merged, dialEndpointsForPeer(peer)...)
	return preferIPv4Endpoints(merged)
}
