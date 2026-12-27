package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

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
	ln, err := net.Listen("tcp", addr)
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
	c.mu.RLock()
	raw := strings.TrimRight(c.config.ServerURL, "/")
	c.mu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), serverHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw+"/v1/info", nil)
	if err != nil {
		return
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return
	}
	var info struct {
		ClientPorts    [][]int `json:"client_ports"`
		PeerEventsHold bool    `json:"peer_events_hold"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info) != nil {
		return
	}
	c.noteClientPorts(info.ClientPorts)
	c.notePeerEventsHold(info.PeerEventsHold)
}

// notePeerEventsHold records whether the server keeps a peer-event read open.
// A missing flag is an older server, or shared hosting: the client then
// leaves that read closed and the heartbeat reloads the peer list.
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

// advertisedListenAddr replaces a wildcard listener host with a usable local
// address of the same IP family.
func advertisedListenAddr(addr string) string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return addr
	}
	return advertisedListenAddrFrom(addr, addrs)
}

// advertisedListenAddrFrom replaces a wildcard listener host with a local
// address of the same IP family, using the host's interface zone resolver.
func advertisedListenAddrFrom(addr string, addrs []net.Addr) string {
	return advertisedListenAddrFromWithZone(addr, addrs, ipv6ZoneForCandidate)
}

// ipv6ZoneResolver resolves the zone needed by a link-local IPv6 address.
type ipv6ZoneResolver func(netip.Addr) (string, bool)

// advertisedListenAddrFromWithZone selects an address of the listener's IP
// family. An empty host is a dual-stack wildcard. Interface discovery and zone
// resolution are separate so selection can be tested deterministically.
func advertisedListenAddrFromWithZone(addr string, addrs []net.Addr, zoneFor ipv6ZoneResolver) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	familyKnown := host != ""
	want6 := false
	if familyKnown {
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return addr
		}
		ip = ip.Unmap()
		if !ip.IsUnspecified() {
			return addr
		}
		want6 = ip.Is6()
	}
	var fallback string
	for _, candidate := range addrs {
		candidateIP, ok := ipFromNetAddr(candidate)
		if !ok {
			continue
		}
		candidateIP = candidateIP.Unmap().WithZone("")
		if familyKnown && candidateIP.Is6() != want6 {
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
		candidateAddr := net.JoinHostPort(candidateIP.String(), port)
		if candidateIP.IsPrivate() {
			return candidateAddr
		}
		if fallback == "" {
			fallback = candidateAddr
		}
	}
	if fallback != "" {
		return fallback
	}
	return addr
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

// acceptLoop accepts incoming peer connections.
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
		if tc, ok := conn.(*net.TCPConn); ok {
			tc.SetNoDelay(true)
			tc.SetReadBuffer(1 << 20)
			tc.SetWriteBuffer(1 << 20)
		}
		go c.handleIncoming(conn)
	}
}

// handleIncoming finishes one incoming peer handshake.
func (c *Client) handleIncoming(conn net.Conn) {
	defer recoverP2P("incoming")
	defer conn.Close()
	peerID, _, communityID, err := client.HandleHandshake(conn, c.identity)
	if err != nil {
		log.Printf("handshake failed from %s: %v", conn.RemoteAddr(), err)
		return
	}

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
	secret := comm.Secret
	c.mu.RLock()
	_, alreadyConnected := c.conns[peerID]
	// This handshake would create a new session. Require a fresh full
	// list at both the initial check and the final installation; an
	// already installed session continues through directMessageCurrentLocked.
	admitted := c.peerListOK[communityID] && c.peerAdmittedLocked(peerID, communityID)
	c.mu.RUnlock()
	if !admitted {
		log.Printf("rejected peer %s: not a current member of %s", shortID(peerID), shortID(communityID))
		return
	}
	if alreadyConnected {
		log.Printf("rejected duplicate peer connection %s in community %s", shortID(peerID), shortID(communityID))
		return
	}

	// Nonce exchange + secure wrap
	localNonce, remoteNonce, err := session.ExchangeNonces(conn)
	if err != nil {
		log.Printf("nonce exchange failed: %v", err)
		return
	}
	sendKey, recvKey := session.DeriveSessionKeys(secret, localNonce, remoteNonce, false)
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
		log.Printf("connection to %s closed, will retry via refresh", shortID(remotePeer))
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
