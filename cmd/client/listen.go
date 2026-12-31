package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"f2f/internal/client"
	"f2f/internal/protocol"
	"f2f/internal/session"
	"golang.org/x/time/rate"
)

// applyRateLimit waits so outgoing file bytes stay within the configured caps.
// The settings cap is shared by every send and is measured in mebibytes per
// second. Zero leaves that cap off; a positive rate_limit_global from the
// configuration file is then used as bytes per second. A per-peer cap, when
// one is set, applies as well. The limiter is rebuilt when the rate changes,
// so a save takes effect on the next chunk. A frame larger than the burst
// cannot wait: the 1 MiB/s floor keeps a 512 KiB chunk inside that burst.
func (c *Client) applyRateLimit(peerID string, n int) error {
	if n <= 0 {
		return nil
	}
	c.mu.Lock()
	bps := uploadBytesPerSecond(c.config)
	if bps <= 0 {
		c.rateGlobal = nil
		c.rateGlobalBps = 0
	} else if c.rateGlobal == nil || c.rateGlobalBps != bps {
		c.rateGlobal = rate.NewLimiter(rate.Limit(bps), limiterBurst(bps))
		c.rateGlobalBps = bps
	}
	if c.config.RateLimitPerPeer > 0 {
		if c.ratePerPeer == nil {
			c.ratePerPeer = map[string]*rate.Limiter{}
		}
		if _, ok := c.ratePerPeer[peerID]; !ok {
			peerBps := c.config.RateLimitPerPeer
			c.ratePerPeer[peerID] = rate.NewLimiter(rate.Limit(peerBps), limiterBurst(peerBps))
		}
	}
	g := c.rateGlobal
	var p *rate.Limiter
	if c.ratePerPeer != nil {
		p = c.ratePerPeer[peerID]
	}
	c.mu.Unlock()
	if g != nil {
		if err := g.WaitN(context.Background(), n); err != nil {
			return err
		}
	}
	if p != nil {
		if err := p.WaitN(context.Background(), n); err != nil {
			return err
		}
	}
	return nil
}

// writeLimited sends a message after applying rate limits.
// New community-scoped paths should use writeLimitedForCommunity instead.
func (c *Client) writeLimited(peerID string, sec *session.SecureConn, msg []byte) error {
	if err := c.applyRateLimit(peerID, len(msg)); err != nil {
		return err
	}
	return sec.WriteMessage(msg)
}

// errDirectConnectionChanged reports that a captured direct session is no
// longer the current admitted session for its community.
var errDirectConnectionChanged = errors.New("direct connection changed")

// writeDirectMessage rechecks the captured session and holds the client read
// lock across the actual write. The session itself is community-scoped; a
// replacement or revoked link cannot slip between the check and the frame.
// Callers must release c.mu before calling this helper.
func (c *Client) writeDirectMessage(peerID, communityID string, sec *session.SecureConn, msg []byte) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if sec == nil || c.directConnForCommunityLocked(peerID, communityID) != sec {
		return errDirectConnectionChanged
	}
	return sec.WriteMessage(msg)
}

// writeLimitedForCommunity applies rate limiting and then rechecks the direct
// session before the write. The final check is after any limiter wait, which
// is where a connection could otherwise be replaced while the caller sleeps.
func (c *Client) writeLimitedForCommunity(peerID, communityID string, sec *session.SecureConn, msg []byte) error {
	if err := c.applyRateLimit(peerID, len(msg)); err != nil {
		return err
	}
	return c.writeDirectMessage(peerID, communityID, sec, msg)
}

// startListener binds the peer port and starts accepting links.
func (c *Client) startListener() error {
	c.listenMu.Lock()
	defer c.listenMu.Unlock()
	return c.bindPeerListenerLocked()
}

// bindPeerListenerLocked opens the peer listener.
// With no server range, it binds listen_addr as configured.
// With ranges, it keeps a saved port that is still allowed, otherwise it
// tries ports inside the union. The caller holds listenMu.
func (c *Client) bindPeerListenerLocked() error {
	c.mu.RLock()
	addr := c.config.ListenAddr
	ranges := append(protocol.PortRanges(nil), c.clientPorts...)
	c.mu.RUnlock()
	if len(ranges) == 0 {
		return c.listenAndSwapLocked(addr)
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		// Only malformed addresses get the historical IPv4 fallback. An empty
		// host is a valid wildcard and must remain dual-stack/IPv6 capable.
		host = "0.0.0.0"
		portText = "0"
	}
	prefer, _ := strconv.Atoi(portText)
	var last error
	for _, port := range ranges.BindOrder(prefer) {
		last = c.listenAndSwapLocked(net.JoinHostPort(host, strconv.Itoa(port)))
		if last == nil {
			return nil
		}
	}
	if last == nil {
		last = errNoClientPort
	}
	return last
}

// errNoClientPort is returned when the server published ranges and none could be bound.
var errNoClientPort = errors.New("no allowed client port could be bound")

// listenAndSwapLocked binds addr, publishes it, and closes the previous listener.
// The new accept loop starts before the old socket is closed, so a rebind
// does not leave the client without a listener. The caller holds listenMu.
func (c *Client) listenAndSwapLocked(addr string) error {
	if _, portText, err := net.SplitHostPort(addr); err == nil {
		if port, err := strconv.Atoi(portText); err == nil && port > 0 && !protocol.ValidClientPort(port) {
			return fmt.Errorf("client port %d is not allowed", port)
		}
	}
	ln, err := listenPeerTCP(addr)
	if err != nil {
		return err
	}
	_, portText, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		_ = ln.Close()
		return err
	}
	port, err := strconv.Atoi(portText)
	if err != nil || !protocol.ValidClientPort(port) {
		_ = ln.Close()
		return fmt.Errorf("client listener has invalid port %q", portText)
	}
	c.mu.Lock()
	old := c.ln
	c.ln = ln
	c.config.ListenAddr = ln.Addr().String()
	shown := c.config.ListenAddr
	c.mu.Unlock()
	log.Printf("P2P listener on %s", shown)
	go c.acceptLoop(ln)
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// noteClientPorts stores the ranges from a successful /v1/info.
// An empty list lifts the restriction and leaves the current port in place.
// When the listener is already open and its port is outside the new ranges,
// the client binds another port inside them.
func (c *Client) noteClientPorts(pairs [][]int) {
	ranges := protocol.RangesFromPairs(pairs)
	c.mu.Lock()
	c.clientPorts = ranges
	started := c.ln != nil
	addr := c.config.ListenAddr
	c.mu.Unlock()
	if !started || len(ranges) == 0 {
		return
	}
	_, portText, err := net.SplitHostPort(addr)
	port, convErr := strconv.Atoi(portText)
	if err == nil && convErr == nil && ranges.Contains(port) {
		return
	}
	c.listenMu.Lock()
	defer c.listenMu.Unlock()
	// Another probe may have rebound while this call waited for the lock.
	c.mu.RLock()
	addr = c.config.ListenAddr
	ranges = append(protocol.PortRanges(nil), c.clientPorts...)
	c.mu.RUnlock()
	_, portText, err = net.SplitHostPort(addr)
	port, convErr = strconv.Atoi(portText)
	if err == nil && convErr == nil && ranges.Contains(port) {
		return
	}
	if err := c.bindPeerListenerLocked(); err != nil {
		log.Printf("P2P port outside the server range, rebind failed: %v", err)
	}
}

// fetchClientPorts asks the server for its peer-port ranges before the first bind.
// A server that is down leaves the usual listen_addr behavior in place.
// The wait matches the later /v1/info probe, so a slow public reply still
// supplies the ranges.
func (c *Client) fetchClientPorts() {
	c.serverConfigMu.Lock()
	defer c.serverConfigMu.Unlock()
	c.mu.RLock()
	raw := strings.TrimRight(c.config.ServerURL, "/")
	configGeneration := c.configGeneration
	themeGeneration := c.themeGeneration
	c.mu.RUnlock()
	result, err := c.getServerInfo(raw, configGeneration, themeGeneration)
	if err != nil || result.statusCode < 200 || result.statusCode >= 300 {
		return
	}
	var info struct {
		ClientPorts    [][]int `json:"client_ports"`
		PeerEventsHold bool    `json:"peer_events_hold"`
		serverSizeInfo
	}
	if json.Unmarshal(result.body, &info) != nil {
		return
	}
	c.noteClientPorts(info.ClientPorts)
	c.notePeerEventsHold(info.PeerEventsHold)
	c.noteServerLimits(info.serverSizeInfo)
}

// notePeerEventsHold records whether the server keeps a peer-event read open.
// A missing flag is an older server: the client then leaves that read closed
// and the heartbeat reloads the peer list.
func (c *Client) notePeerEventsHold(hold bool) {
	c.mu.Lock()
	c.peerEventsHold = hold
	c.mu.Unlock()
}

// holdsPeerEvents reports whether this client should long-poll the server.
func (c *Client) holdsPeerEvents() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.peerEventsHold
}

// listenPeerTCP binds the peer port. A wildcard IPv4 address is opened as a
// dual-stack socket when IPv6 is available, so one listener accepts both
// families. If that bind fails, the original IPv4 address is kept.
func listenPeerTCP(addr string) (net.Listener, error) {
	dual, fallback := dualStackListenAddr(addr)
	ln, err := net.Listen("tcp", dual)
	if err == nil || !fallback {
		return ln, err
	}
	return net.Listen("tcp", addr)
}

// dualStackListenAddr rewrites an IPv4 wildcard listener to [::].
// The boolean is true when the caller should fall back to the original address.
func dualStackListenAddr(addr string) (string, bool) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, false
	}
	if host == "" || host == "0.0.0.0" {
		return net.JoinHostPort("::", port), true
	}
	return addr, false
}

// advertisedListenAddr replaces a wildcard listener host with a usable local
// address. Dual-stack listeners prefer a private IPv4 address, so a LAN that
// blocks IPv6 can still open the direct connection.
func advertisedListenAddr(addr string) string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return addr
	}
	return advertisedListenAddrFrom(addr, addrs)
}

// lanListenEndpoints returns the local addresses announced on the LAN, IPv4
// first. The list is capped so one announcement stays small.
func lanListenEndpoints(addr string) []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	return lanListenEndpointsFrom(addr, addrs, ipv6ZoneForCandidate)
}

// advertisedListenAddrFrom replaces a wildcard listener host with a local
// address, using the host's interface zone resolver. A dual-stack listener
// prefers IPv4 so a local network that ignores IPv6 can still connect.
func advertisedListenAddrFrom(addr string, addrs []net.Addr) string {
	return advertisedListenAddrFromWithZone(addr, addrs, ipv6ZoneForCandidate)
}

// ipv6ZoneResolver resolves the zone needed by a link-local IPv6 address.
type ipv6ZoneResolver func(netip.Addr) (string, bool)

// advertisedListenAddrFromWithZone selects a local address for the listener.
// An IPv4 wildcard stays in IPv4. An empty host or [::] is dual-stack and
// prefers a private IPv4 address, then IPv6. Interface discovery and zone
// resolution are separate so selection can be tested deterministically.
func advertisedListenAddrFromWithZone(addr string, addrs []net.Addr, zoneFor ipv6ZoneResolver) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	family, ok := listenFamily(host)
	if !ok {
		return addr
	}
	if family == listenSpecific {
		return addr
	}
	best := ""
	bestRank := 100
	for _, candidate := range rankedLocalAddrs(addrs, family, zoneFor) {
		if candidate.rank < bestRank {
			bestRank = candidate.rank
			best = net.JoinHostPort(candidate.ip.String(), port)
		}
	}
	if best != "" {
		return best
	}
	return addr
}

// listenSpecific means the configured host is already a concrete address.
const (
	listenSpecific = iota
	listenIPv4
	listenDual
)

// listenFamily classifies a listener host. A concrete address is left unchanged.
// 0.0.0.0 stays IPv4-only only when the dual-stack bind itself failed and the
// saved address is still the IPv4 wildcard. [::] and an empty host are dual-stack.
func listenFamily(host string) (int, bool) {
	if host == "" {
		return listenDual, true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return 0, false
	}
	ip = ip.Unmap()
	if !ip.IsUnspecified() {
		return listenSpecific, true
	}
	if ip.Is4() {
		return listenIPv4, true
	}
	return listenDual, true
}

// localAddr is one interface address and its LAN preference rank.
// A lower rank is preferred: private IPv4, then unique-local IPv6, then the rest.
type localAddr struct {
	ip   netip.Addr
	rank int
}

// rankedLocalAddrs lists usable interface addresses for one listener family.
func rankedLocalAddrs(addrs []net.Addr, family int, zoneFor ipv6ZoneResolver) []localAddr {
	var out []localAddr
	for _, candidate := range addrs {
		candidateIP, ok := ipFromNetAddr(candidate)
		if !ok {
			continue
		}
		candidateIP = candidateIP.Unmap().WithZone("")
		if family == listenIPv4 && candidateIP.Is6() {
			continue
		}
		if candidateIP.IsLoopback() || candidateIP.IsUnspecified() || candidateIP.IsMulticast() {
			continue
		}
		if candidateIP.Is6() && candidateIP.IsLinkLocalUnicast() {
			if zoneFor == nil {
				continue
			}
			zone, ok := zoneFor(candidateIP)
			if !ok || zone == "" {
				continue
			}
			candidateIP = candidateIP.WithZone(zone)
		}
		out = append(out, localAddr{ip: candidateIP, rank: localAddrRank(candidateIP)})
	}
	return out
}

// localAddrRank orders LAN addresses. Private IPv4 comes first so a dual-stack
// client remains reachable on an IPv4-only local network.
func localAddrRank(ip netip.Addr) int {
	ip = ip.WithZone("")
	switch {
	case ip.Is4() && ip.IsPrivate():
		return 0
	case ip.Is6() && ip.IsPrivate():
		return 1
	case ip.Is4():
		return 2
	case ip.Is6() && !ip.IsLinkLocalUnicast():
		return 3
	default:
		return 4
	}
}

// lanListenEndpointsFrom builds the capped LAN announcement list, IPv4 first.
// A concrete listen address is announced alone. An IPv4-only listener omits IPv6.
func lanListenEndpointsFrom(addr string, addrs []net.Addr, zoneFor ipv6ZoneResolver) []string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil
	}
	family, ok := listenFamily(host)
	if !ok {
		return nil
	}
	if family == listenSpecific {
		ip, err := netip.ParseAddr(host)
		if err != nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
			return nil
		}
		return []string{net.JoinHostPort(ip.Unmap().WithZone("").String(), port)}
	}
	rankFamily := listenDual
	if family == listenIPv4 {
		rankFamily = listenIPv4
	}
	ranked := rankedLocalAddrs(addrs, rankFamily, zoneFor)
	// Link-local addresses carry a zone that the other machine cannot use.
	// The receiver dials the packet source instead.
	filtered := ranked[:0]
	for _, candidate := range ranked {
		if candidate.ip.IsLinkLocalUnicast() {
			continue
		}
		filtered = append(filtered, candidate)
	}
	for i := 0; i < len(filtered); i++ {
		for j := i + 1; j < len(filtered); j++ {
			if filtered[j].rank < filtered[i].rank {
				filtered[i], filtered[j] = filtered[j], filtered[i]
			}
		}
	}
	out := make([]string, 0, lanMaxAddrs)
	seen := map[string]bool{}
	for _, candidate := range filtered {
		endpoint := net.JoinHostPort(candidate.ip.WithZone("").String(), port)
		if seen[endpoint] {
			continue
		}
		seen[endpoint] = true
		out = append(out, endpoint)
		if len(out) == lanMaxAddrs {
			break
		}
	}
	return out
}

// ipFromNetAddr converts the IP address forms returned by the net package.
func ipFromNetAddr(addr net.Addr) (netip.Addr, bool) {
	switch a := addr.(type) {
	case *net.IPNet:
		return netip.AddrFromSlice(a.IP)
	case *net.IPAddr:
		return netip.AddrFromSlice(a.IP)
	default:
		return netip.Addr{}, false
	}
}

// ipv6ZoneForCandidate finds the interface name for a link-local IPv6 address.
func ipv6ZoneForCandidate(target netip.Addr) (string, bool) {
	target = target.WithZone("")
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", false
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, candidate := range addrs {
			ip, ok := ipFromNetAddr(candidate)
			if !ok {
				continue
			}
			if ip.Unmap().WithZone("") == target {
				return iface.Name, true
			}
		}
	}
	return "", false
}

// recoverP2P contains a panic at a peer-goroutine boundary.
// Validation remains the primary defense; this only prevents process termination.
func recoverP2P(where string) {
	if r := recover(); r != nil {
		log.Printf("P2P %s panic: %v", where, r)
	}
}

// maxPeerHandshakes is how many incoming peer handshakes may run at once.
// A flood of unfinished sockets is closed instead of starting another goroutine.
const maxPeerHandshakes = 64

// acceptLoop accepts incoming peer connections and tunes each socket for
// interactive traffic and dead-link detection.
func (c *Client) acceptLoop(ln net.Listener) {
	defer recoverP2P("accept loop")
	for {
		conn, err := ln.Accept()
		if err != nil {
			// A rebind closes the previous listener. That exit is expected.
			c.mu.RLock()
			replaced := c.ln != ln
			c.mu.RUnlock()
			if !replaced {
				log.Printf("accept error: %v", err)
			}
			return
		}
		client.TuneTCP(conn)
		if c.handshakeSlots == nil {
			c.handshakeSlots = make(chan struct{}, maxPeerHandshakes)
		}
		select {
		case c.handshakeSlots <- struct{}{}:
			go func() {
				defer func() { <-c.handshakeSlots }()
				c.handleIncoming(conn)
			}()
		default:
			log.Printf("handshake refused from %s: too many in progress", conn.RemoteAddr())
			conn.Close()
		}
	}
}

// handleIncoming finishes one incoming peer handshake.
func (c *Client) handleIncoming(conn net.Conn) {
	defer recoverP2P("incoming")
	defer conn.Close()
	pending, err := client.BeginHandshake(conn, c.identity)
	if err != nil {
		log.Printf("handshake failed from %s: %v", conn.RemoteAddr(), err)
		return
	}
	peerID, communityID := pending.PeerID, pending.CommunityID

	// Capture the community configuration used for the handshake. The nonce
	// exchange can outlive a leave/rejoin, so the final install must recheck
	// this exact snapshot rather than accepting a new generation's membership.
	c.mu.RLock()
	var comm CommunityConfig
	joined := false
	for _, candidate := range c.config.Communities {
		if candidate.ID == communityID {
			comm = candidate
			joined = true
			break
		}
	}
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	if !joined || comm.Secret == "" {
		log.Printf("rejected peer %s: unknown community %s", shortID(peerID), shortID(communityID))
		return
	}
	c.mu.RLock()
	_, alreadyConnected := c.conns[peerID]
	// This handshake would create a new session. Require a fresh full
	// list at both the initial check and the final installation; an
	// already installed session continues through directMessageCurrentLocked.
	fresh := c.peerListOK[communityID]
	fallback := c.directoryFallbackLocked(communityID, time.Now())
	admitted := c.newSessionAllowedLocked(peerID, communityID)
	c.mu.RUnlock()
	if !admitted && !fallback {
		// The dialer may already be a member while this client still holds
		// the list from before that join. Reload once before refusing.
		c.refreshIncomingAdmission(comm, server, generation)
		c.mu.RLock()
		fresh = c.peerListOK[communityID]
		admitted = c.newSessionAllowedLocked(peerID, communityID)
		_, alreadyConnected = c.conns[peerID]
		c.mu.RUnlock()
	}
	if !admitted {
		if !fresh && !fallback {
			log.Printf("rejected peer %s: peer list for %s is not fresh", shortID(peerID), shortID(communityID))
		} else {
			log.Printf("rejected peer %s: not a current member of %s", shortID(peerID), shortID(communityID))
		}
		return
	}
	c.mu.Lock()
	c.noteKnownMemberLocked(communityID, peerID, time.Now())
	if fallback {
		c.ensureDirectoryPeerVisibleLocked(communityID, peerID, "", "")
	}
	c.mu.Unlock()
	if alreadyConnected {
		log.Printf("rejected duplicate peer connection %s in community %s", shortID(peerID), shortID(communityID))
		return
	}
	c.mu.RLock()
	blocked := c.peerIncompatibleLocked(peerID, communityID)
	c.mu.RUnlock()
	if blocked {
		log.Printf("rejected peer %s: incompatible version in %s", shortID(peerID), shortID(communityID))
		return
	}

	// The challenge and the session keys follow admission, so a refused peer
	// never receives the responder challenge.
	sendKey, recvKey, err := pending.Finish(conn)
	if err != nil {
		log.Printf("handshake finish failed: %v", err)
		if client.HandshakeMismatch(err) {
			c.mu.Lock()
			c.noteDirectStopLocked(peerID, communityID)
			c.mu.Unlock()
		}
		return
	}
	sec, err := session.NewSecureConn(conn, sendKey, recvKey)
	if err != nil {
		log.Printf("secure conn: %v", err)
		return
	}

	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		c.mu.Unlock()
		log.Printf("rejected stale peer connection %s in community %s", shortID(peerID), shortID(communityID))
		return
	}
	if !c.installAdmittedDirectConnLocked(peerID, communityID, sec) {
		c.mu.Unlock()
		log.Printf("rejected duplicate peer connection %s in community %s", shortID(peerID), shortID(communityID))
		return
	}
	c.mu.Unlock()
	log.Printf("secure P2P established with %s in community %s", shortID(peerID), shortID(communityID))
	go c.shareProfileWith(peerID, communityID, sec, server)
	go c.sendPendingChatToPeer(peerID)
	go c.resumePending()
	c.messageLoop(sec, peerID, communityID)
}

// messageLoop reads frames from one connected peer.
func (c *Client) messageLoop(sec *session.SecureConn, remotePeer, communityID string) {
	defer recoverP2P("message loop")
	defer func() {
		sec.Close()
		c.downloadWriteMu.Lock()
		c.mu.Lock()
		removed := c.removeDirectConnLocked(remotePeer, communityID, sec)
		// An active download must not keep its slot after the peer is gone.
		// Interrupted waits until the peer returns; it does not block the queue.
		// A replaced session must not interrupt rows owned by the new session.
		if removed {
			for _, dl := range c.downloads {
				if dl != nil && dl.PeerID == remotePeer && dl.CommunityID == communityID && dl.Status == "active" && !dl.RangeDone {
					dl.Status = "interrupted"
					resetTransferSpeed(dl)
				}
			}
		}
		c.mu.Unlock()
		c.downloadWriteMu.Unlock()
		log.Printf("connection to %s closed", shortID(remotePeer))
		if removed {
			// Only the loop that owned the link may open a new one.
			// A leave, kick, or replacement already dropped the session, so
			// those paths leave removed false and do not start a new dial.
			c.reconnectClosedPeer(remotePeer, communityID)
		}
		c.promoteDownloads()
		c.promoteUploads()
	}()
	for {
		msg, err := sec.ReadMessage()
		if err != nil {
			if err != io.EOF {
				log.Printf("read from %s: %v (will reconnect)", shortID(remotePeer), err)
			}
			return
		}
		c.mu.RLock()
		current := c.directMessageCurrentLocked(remotePeer, communityID, sec)
		c.mu.RUnlock()
		if !current {
			// A replaced or revoked session must not inject frames into the
			// community that the old connection used to serve.
			return
		}
		c.handleMessageForSession(remotePeer, communityID, msg, sec)
	}
}
