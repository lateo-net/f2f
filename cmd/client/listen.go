package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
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
func (c *Client) applyRateLimit(peerID string, n int) {
	if n <= 0 {
		return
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
		g.WaitN(context.Background(), n)
	}
	if p != nil {
		p.WaitN(context.Background(), n)
	}
}

// writeLimited sends a message after applying rate limits.
func (c *Client) writeLimited(peerID string, sec *session.SecureConn, msg []byte) error {
	c.applyRateLimit(peerID, len(msg))
	return sec.WriteMessage(msg)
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
	if err != nil || host == "" {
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
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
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
	if json.NewDecoder(resp.Body).Decode(&info) != nil {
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

// advertisedListenAddr replaces a wildcard listener host with a usable local IPv4 address.
func advertisedListenAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	ip := net.ParseIP(host)
	if ip != nil && !ip.IsUnspecified() {
		return addr
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return addr
	}
	var fallback string
	for _, candidate := range addrs {
		ipNet, ok := candidate.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() || ipNet.IP.To4() == nil {
			continue
		}
		candidateAddr := net.JoinHostPort(ipNet.IP.To4().String(), port)
		if ipNet.IP.IsPrivate() {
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

// acceptLoop accepts incoming peer connections.
func (c *Client) acceptLoop(ln net.Listener) {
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
	defer conn.Close()
	peerID, _, communityID, err := client.HandleHandshake(conn)
	if err != nil {
		log.Printf("handshake failed from %s: %v", conn.RemoteAddr(), err)
		return
	}

	// Find the secret for this community
	c.mu.RLock()
	var secret string
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	c.mu.RUnlock()
	if secret == "" {
		log.Printf("rejected peer %s: unknown community %s", peerID[:8], communityID[:8])
		return
	}

	// Nonce exchange + secure wrap
	localNonce, remoteNonce, err := session.ExchangeNonces(conn)
	if err != nil {
		log.Printf("nonce exchange failed: %v", err)
		return
	}
	key := session.DeriveKey(secret, localNonce, remoteNonce)
	sec, err := session.NewSecureConn(conn, key)
	if err != nil {
		log.Printf("secure conn: %v", err)
		return
	}

	log.Printf("secure P2P established with %s in community %s", peerID[:8], communityID[:8])
	c.mu.Lock()
	c.conns[peerID] = sec
	delete(c.relayMode, peerID)
	if c.linkCommunity == nil {
		c.linkCommunity = map[string]string{}
	}
	c.linkCommunity[peerID] = communityID
	server := c.config.ServerURL
	c.mu.Unlock()
	go c.shareProfileWith(peerID, communityID, sec, server)
	go c.sendPendingChatToPeer(peerID)
	go c.resumePending()
	c.messageLoop(sec, peerID, communityID)
}

// messageLoop reads frames from one connected peer.
func (c *Client) messageLoop(sec *session.SecureConn, remotePeer, communityID string) {
	defer func() {
		sec.Close()
		c.mu.Lock()
		delete(c.conns, remotePeer)
		// An active download must not keep its slot after the peer is gone.
		// Interrupted waits until the peer returns; it does not block the queue.
		for _, dl := range c.downloads {
			if dl != nil && dl.PeerID == remotePeer && dl.Status == "active" {
				dl.Status = "interrupted"
				resetTransferSpeed(dl)
			}
		}
		c.mu.Unlock()
		log.Printf("connection to %s closed, will retry via refresh", shortID(remotePeer))
		c.promoteDownloads()
		c.promoteUploads()
	}()
	for {
		msg, err := sec.ReadMessage()
		if err != nil {
			if err != io.EOF {
				log.Printf("read from %s: %v (will reconnect)", remotePeer[:8], err)
			}
			return
		}
		c.handleMessage(remotePeer, communityID, msg)
	}
}
