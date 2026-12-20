package main

import (
	"encoding/base64"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"f2f/internal/client"
)

// defaultAvatar is the fixed picture shown for the bot in the chats.
// The white shape is the Font Awesome Free 6.7.2 solid "robot" icon
// (CC BY 4.0, Fonticons, Inc., https://fontawesome.com/license/free),
// drawn into the blue circle. The path is stored here so the avatar
// does not need a connection to fontawesome.com.
// Base64 is required: a percent-encoded SVG turns spaces into "+", and a
// browser does not treat "+" as a space in a data URL, so the picture
// fails and only the round CSS background remains.
func defaultAvatar() string {
	const robot = `M320 0c17.7 0 32 14.3 32 32l0 64 120 0c39.8 0 72 32.2 72 72l0 272c0 39.8-32.2 72-72 72l-304 0c-39.8 0-72-32.2-72-72l0-272c0-39.8 32.2-72 72-72l120 0 0-64c0-17.7 14.3-32 32-32zM208 384c-8.8 0-16 7.2-16 16s7.2 16 16 16l32 0c8.8 0 16-7.2 16-16s-7.2-16-16-16l-32 0zm96 0c-8.8 0-16 7.2-16 16s7.2 16 16 16l32 0c8.8 0 16-7.2 16-16s-7.2-16-16-16l-32 0zm96 0c-8.8 0-16 7.2-16 16s7.2 16 16 16l32 0c8.8 0 16-7.2 16-16s-7.2-16-16-16l-32 0zM264 256a40 40 0 1 0 -80 0 40 40 0 1 0 80 0zm152 40a40 40 0 1 0 0-80 40 40 0 1 0 0 80zM48 224l16 0 0 192-16 0c-26.5 0-48-21.5-48-48l0-96c0-26.5 21.5-48 48-48zm544 0c26.5 0 48 21.5 48 48l0 96c0 26.5-21.5 48-48 48l-16 0 0-192 16 0z`
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><circle cx="32" cy="32" r="32" fill="#4a90d9"/><path fill="#fff" transform="translate(6 11.2) scale(0.08125)" d="` + robot + `"/></svg>`
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
}

// safeAvatarData keeps a data-URL image that can be placed in an img src.
// Anything else is dropped so a stored value cannot break the page.
func safeAvatarData(s string) string {
	if !strings.HasPrefix(s, "data:image/") || len(s) > 300000 || strings.ContainsAny(s, "\"'<>") {
		return ""
	}
	return s
}

// heartbeatInterval is how often the client refreshes the server link and the peer list.
const heartbeatInterval = 8 * time.Second

// heartbeatLoop keeps presence, the peer list, and the server banner fresh.
// The wall is refreshed on its own, slower cadence.
func (c *Client) heartbeatLoop() {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	var lastWall time.Time
	beat := func() {
		c.probeServer()
		c.sendPresence(true)
		c.refreshModerator()
		c.refreshModPolicies()
		c.refreshWallPosts()
		c.refreshWordFilters()
		c.refreshPeers()
		c.retryChatDeliveries()
		c.mu.RLock()
		up := c.serverOK
		c.mu.RUnlock()
		if up && (lastWall.IsZero() || time.Since(lastWall) >= wallSyncInterval) {
			lastWall = time.Now()
			// Presence carries the wall revision once the server is new enough.
			// Until that header has been seen, keep the timed download.
			if !c.wallHintsSeen() {
				go c.syncAllWalls()
			}
			go c.pullWorkflowHooks()
		}
	}
	beat()
	for range ticker.C {
		beat()
	}
}

// sendAllPresence tells the server this client is still here.
// A failed call is not logged: probeServer records connected or disconnected
// with the server address.
// A refresh header on this path is ignored. The heartbeat uses sendPresence
// so an upload does not start a second upload from its own presence.
func (c *Client) sendAllPresence() {
	c.sendPresence(false)
}

// sendPresence tells the server this client is still here.
// honorRefresh uploads the index when the server asks, and applies the wall
// and signal hints. A renewal ("1") waits indexRefreshGap. A missing index
// ("2") waits indexMissingRefreshGap. The returned set lists communities
// whose index the server still holds. A failed call is not logged.
func (c *Client) sendPresence(honorRefresh bool) map[string]bool {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	endpoint := advertisedListenAddr(c.config.ListenAddr)
	server := c.config.ServerURL
	name := c.config.Nickname
	c.mu.RUnlock()
	held := map[string]bool{}
	for _, comm := range comms {
		reply, err := client.SendPresence(server, comm.ID, endpoint, name, c.identity)
		if err != nil {
			continue
		}
		c.noteServerVersion(reply.Version)
		if reply.IndexHeld {
			held[comm.ID] = true
		}
		if honorRefresh && reply.Refresh != "" {
			c.noteIndexRefresh(comm.ID, reply.Refresh)
		}
		if honorRefresh {
			c.noteWallRev(comm, reply)
			c.noteSignal(comm, reply)
		}
		c.noteThemeRev(reply.ThemesRev)
	}
	return held
}

// noteServerVersion logs the server build once, and again only if it changes.
// An empty value means the server did not accept this client, so nothing is written.
func (c *Client) noteServerVersion(v string) {
	v = strings.TrimSpace(v)
	if v == "" || strings.ContainsAny(v, "\r\n") {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.serverVer == v {
		return
	}
	c.serverVer = v
	log.Printf("server version %s", v)
}

// peerEventLoop waits on the server for joins, leaves, and nickname or endpoint changes.
// The wait starts only when /v1/info says the server holds the read. Shared
// hosting, and an older server that does not publish that flag, leave the
// read closed: one Python process often serves one request, and a 20-second
// wait hides the presence probe. One community is polled at a time. A missed
// stretch of events reloads the full list. A down server pauses two seconds.
// The heartbeat still reloads the peer list.
func (c *Client) peerEventLoop() {
	hc := &http.Client{Timeout: 30 * time.Second}
	since := map[string]int64{}
	next := 0
	for {
		if !c.holdsPeerEvents() {
			time.Sleep(heartbeatInterval)
			continue
		}
		c.mu.RLock()
		comms := append([]CommunityConfig(nil), c.config.Communities...)
		server := c.config.ServerURL
		c.mu.RUnlock()
		if len(comms) == 0 {
			time.Sleep(2 * time.Second)
			continue
		}
		if next >= len(comms) {
			next = 0
		}
		comm := comms[next]
		next++
		if comm.ID == "" {
			continue
		}
		page, err := client.WaitPeerEvents(server, comm.ID, since[comm.ID], c.identity, hc)
		if err != nil {
			time.Sleep(2 * time.Second)
			continue
		}
		if page.Seq >= since[comm.ID] {
			since[comm.ID] = page.Seq
		}
		if page.Reset {
			c.refreshPeers()
			continue
		}
		c.applyPeerEvents(comm.ID, page)
	}
}

// applyPeerEvents updates one community's member list from a server push.
func (c *Client) applyPeerEvents(cid string, page client.PeerEventPage) {
	if len(page.Events) == 0 {
		return
	}
	c.mu.Lock()
	list := append([]PeerView(nil), c.peers[cid]...)
	save := false
	for _, ev := range page.Events {
		if ev.PeerID == "" || ev.PeerID == c.identity.ID {
			continue
		}
		if !ev.Online {
			kept := make([]PeerView, 0, len(list))
			for _, p := range list {
				if p.PeerID != ev.PeerID {
					kept = append(kept, p)
				}
			}
			list = kept
			continue
		}
		delete(c.relayMode, ev.PeerID)
		found := false
		for i := range list {
			if list[i].PeerID != ev.PeerID {
				continue
			}
			list[i].Endpoint = ev.Endpoint
			list[i].Name = ev.Name
			list[i].LastSeen = time.Now().Unix()
			found = true
			break
		}
		if !found {
			list = append(list, PeerView{
				PeerID:   ev.PeerID,
				Endpoint: ev.Endpoint,
				Name:     ev.Name,
				LastSeen: time.Now().Unix(),
			})
		}
		if ev.Endpoint != "" && c.config.RecentPeers[ev.PeerID] != ev.Endpoint {
			if c.config.RecentPeers == nil {
				c.config.RecentPeers = map[string]string{}
			}
			c.config.RecentPeers[ev.PeerID] = ev.Endpoint
			save = true
		}
	}
	c.peers[cid] = list
	c.mu.Unlock()
	if save {
		if err := c.saveConfig(); err != nil {
			log.Printf("save config: %v", err)
		}
	}
	c.autoConnectCommunity(cid)
}

// refreshPeers asks the server for the current member list.
func (c *Client) refreshPeers() {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	c.mu.RUnlock()

	for _, comm := range comms {
		list, err := client.FetchPeers(server, comm.ID, c.identity)
		if err != nil {
			continue
		}
		var views []PeerView
		for _, p := range list {
			views = append(views, PeerView{
				PeerID:   p.PeerID,
				Endpoint: p.Endpoint,
				Name:     p.Name,
				LastSeen: p.LastSeen,
			})
		}
		c.mu.Lock()
		c.peers[comm.ID] = views
		changed := false
		profileChanged := false
		for _, p := range views {
			if c.config.RecentPeers[p.PeerID] != p.Endpoint {
				c.config.RecentPeers[p.PeerID] = p.Endpoint
				changed = true
			}
			if c.notePresenceProfile(p.PeerID, comm.ID, p.Name) {
				profileChanged = true
			}
		}
		c.mu.Unlock()
		if changed {
			c.saveConfig()
		}
		if profileChanged {
			c.saveProfiles()
		}
		c.autoConnectCommunity(comm.ID)
	}
	c.resumePending()
	c.reassignStalled()
}

// autoConnectCommunity starts one outgoing connection for each newly online peer.
func (c *Client) autoConnectCommunity(cid string) {
	c.mu.RLock()
	if c.identity == nil || c.config.ServerURL == "" {
		c.mu.RUnlock()
		return
	}
	var secret string
	for _, comm := range c.config.Communities {
		if comm.ID == cid {
			secret = comm.Secret
			break
		}
	}
	peers := append([]PeerView(nil), c.peers[cid]...)
	server := c.config.ServerURL
	c.mu.RUnlock()
	if secret == "" {
		return
	}
	for _, peer := range peers {
		// A stable ID ordering makes exactly one endpoint initiate each connection.
		if peer.PeerID == "" || c.identity.ID > peer.PeerID || peer.Endpoint == "" {
			continue
		}
		key := cid + "|" + peer.PeerID
		c.mu.Lock()
		_, connected := c.conns[peer.PeerID]
		if connected || c.relayMode[peer.PeerID] || c.dialing[key] {
			c.mu.Unlock()
			continue
		}
		c.dialing[key] = true
		c.mu.Unlock()
		go c.connectPeer(cid, peer.PeerID, peer.Endpoint, secret, server, key)
	}
}

// connectPeer establishes a direct link, then requests reciprocal dialing for relay fallback.
func (c *Client) connectPeer(cid, peerID, endpoint, secret, server, key string) {
	defer func() {
		c.mu.Lock()
		delete(c.dialing, key)
		c.mu.Unlock()
	}()
	sec, err := client.DialPeer(endpoint, secret, c.identity, cid)
	if err != nil {
		c.mu.Lock()
		c.relayMode[peerID] = true
		if c.linkCommunity == nil {
			c.linkCommunity = map[string]string{}
		}
		c.linkCommunity[peerID] = cid
		c.mu.Unlock()
		go c.shareProfileWith(peerID, cid, nil, server)
		if signalErr := client.SendSignal(server, cid, peerID, "DIAL "+advertisedListenAddr(c.config.ListenAddr), c.identity); signalErr != nil {
			log.Printf("automatic connection to %s failed; relay signal: %v", peerID[:8], signalErr)
		}
		return
	}
	c.mu.Lock()
	if existing := c.conns[peerID]; existing != nil {
		c.mu.Unlock()
		sec.Close()
		return
	}
	c.conns[peerID] = sec
	delete(c.relayMode, peerID)
	if c.linkCommunity == nil {
		c.linkCommunity = map[string]string{}
	}
	c.linkCommunity[peerID] = cid
	c.mu.Unlock()
	log.Printf("automatic P2P connection established with %s in community %s", peerID[:8], cid[:8])
	go c.shareProfileWith(peerID, cid, sec, server)
	go c.sendPendingChatToPeer(peerID)
	go c.resumePending()
	go c.messageLoop(sec, peerID, cid)
}

// handleConnectUI opens a peer link from the local page.
func (c *Client) handleConnectUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Community string `json:"community"`
		Peer      string `json:"peer"`
	}
	_ = decodeJSON(r, 4096, &req)
	// find endpoint
	c.mu.RLock()
	var endpoint, secret, cid string
	for id, peers := range c.peers {
		if id == req.Community || (len(id) >= 8 && id[:8] == req.Community) {
			cid = id
			for _, p := range peers {
				if p.PeerID == req.Peer || (len(p.PeerID) >= 8 && p.PeerID[:8] == req.Peer) {
					endpoint = p.Endpoint
					break
				}
			}
		}
	}
	for _, comm := range c.config.Communities {
		if comm.ID == cid {
			secret = comm.Secret
			break
		}
	}
	c.mu.RUnlock()
	if endpoint == "" || secret == "" {
		http.Error(w, "peer or community not found", http.StatusNotFound)
		return
	}
	// try direct
	sec, err := client.DialPeer(endpoint, secret, c.identity, cid)
	if err != nil {
		// fallback: mark as relay mode and signal
		c.mu.Lock()
		c.relayMode[req.Peer] = true
		if c.linkCommunity == nil {
			c.linkCommunity = map[string]string{}
		}
		c.linkCommunity[req.Peer] = cid
		server := c.config.ServerURL
		c.mu.Unlock()
		go c.shareProfileWith(req.Peer, cid, nil, server)
		if signalErr := client.SendSignal(server, cid, req.Peer, "DIAL "+advertisedListenAddr(c.config.ListenAddr), c.identity); signalErr != nil {
			http.Error(w, fmt.Sprintf("direct failed (%v); relay signaling failed (%v)", err, signalErr), http.StatusBadGateway)
			return
		}
		fmt.Fprintf(w, "direct failed (%v), switched to relay mode", err)
		return
	}
	c.mu.Lock()
	c.conns[req.Peer] = sec
	delete(c.relayMode, req.Peer)
	if c.linkCommunity == nil {
		c.linkCommunity = map[string]string{}
	}
	c.linkCommunity[req.Peer] = cid
	server := c.config.ServerURL
	c.mu.Unlock()
	go c.shareProfileWith(req.Peer, cid, sec, server)
	go c.sendPendingChatToPeer(req.Peer)
	go c.resumePending()
	go c.messageLoop(sec, req.Peer, cid)
	fmt.Fprint(w, "connected")
}

// signalLoop reads relay signals and opens the requested links.
func (c *Client) signalLoop() {
	tick := time.NewTicker(15 * time.Second)
	slow := time.NewTicker(8 * time.Minute)
	defer tick.Stop()
	defer slow.Stop()
	for {
		select {
		case <-tick.C:
			// With the presence flag, this tick only reads communities that
			// have something queued. Without it, every community is read.
			c.pollSignals(true)
		case <-slow.C:
			if c.signalHintsSeen() {
				c.pollSignals(false)
			}
		}
	}
}
