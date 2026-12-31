package main

import (
	"encoding/base64"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"f2f/internal/client"
	"f2f/internal/protocol"
	"f2f/internal/session"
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
		c.askServerSight()
		c.directoryRound()
		if !c.serverWorkAllowed() {
			// The probe is the only server call while the server is down or
			// while this peer is waiting out the return spread. Direct chat
			// retries stay local.
			c.retryChatDeliveries()
			return
		}
		c.sendPresence(true)
		c.refreshModerator()
		c.rotateDueCommunities()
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

// invalidatePeerAdmissionForConfig marks one community's cached list stale if
// the request still belongs to the current server and configuration. It is used
// when a heartbeat, event poll, or full-list request can no longer prove that
// the cached admission is current. Existing direct sessions are left intact.
func (c *Client) invalidatePeerAdmissionForConfig(comm CommunityConfig, server string, generation uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		return
	}
	if c.peerListOK == nil {
		c.peerListOK = make(map[string]bool)
	}
	c.peerListOK[comm.ID] = false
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
	publicEndpoint := c.config.PublicEndpoint
	server := c.config.ServerURL
	name := c.config.Nickname
	generation := c.configGeneration
	themeGeneration := c.themeGeneration
	c.mu.RUnlock()
	held := map[string]bool{}
	if !c.serverWorkAllowed() {
		return held
	}
	for _, comm := range comms {
		reply, err := client.SendPresence(server, comm.ID, endpoint, publicEndpoint, name, c.identity, comm.Secret)
		if err != nil && comm.PreviousSecret != "" {
			reply, err = client.SendPresence(server, comm.ID, endpoint, publicEndpoint, name, c.identity, comm.PreviousSecret)
		}
		if err != nil {
			if status, httpErr := client.HTTPStatus(err); httpErr {
				c.noteServerHTTPStatus(status)
			}
			c.invalidatePeerAdmissionForConfig(comm, server, generation)
			continue
		}
		c.mu.RLock()
		current := c.communityRequestCurrentLocked(comm, server, generation)
		c.mu.RUnlock()
		if !current {
			continue
		}
		comm = c.secretWorkAfterPresence(comm, server, reply)
		c.noteSecretRotateDue(comm.ID, reply)
		c.noteServerVersion(reply.Version)
		c.noteCommunityItemCounts(comm, server, generation, reply)
		if reply.IndexHeld {
			held[comm.ID] = true
		}
		if honorRefresh && reply.Refresh != "" {
			c.noteIndexRefresh(server, generation, comm.ID, reply.Refresh)
		}
		if honorRefresh {
			c.noteWallRev(comm, server, generation, reply)
			c.noteSignal(comm, server, generation, reply)
		}
		c.noteThemeRevForConfig(reply.ThemesRev, server, themeGeneration)
	}
	return held
}

// noteServerVersion logs the server build once, and again only if it changes.
// An empty value means the server did not announce a version, so nothing is written.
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

// updatePeerEventCursor advances a community cursor and reports whether the
// page requires a full peer-list refresh. A server restart can make seq go
// backwards, so reset and backwards pages both reset the cursor to the
// server's current sequence instead of leaving the client stuck.
func updatePeerEventCursor(since map[string]int64, cid string, page client.PeerEventPage) bool {
	previous := since[cid]
	since[cid] = page.Seq
	return page.Reset || page.Seq < previous
}

// peerEventLoop waits on the server for joins, leaves, and nickname or endpoint changes.
// The wait starts only when /v1/info says the server holds the read. Shared
// hosting, and an older server that does not publish that flag, leave the
// read closed: one Python process often serves one request, and a 20-second
// wait hides the presence probe. One community is polled at a time. A missed
// stretch of events reloads the full list. A down server pauses two seconds.
// The heartbeat still reloads the peer list.
func (c *Client) peerEventLoop() {
	hc := &http.Client{Timeout: 30 * time.Second, Transport: client.WrapRejoinTransport(http.DefaultTransport)}
	since := map[string]int64{}
	var sinceGeneration uint64
	var sinceServer string
	cursorConfigSet := false
	next := 0
	for {
		if !c.holdsPeerEvents() || !c.serverWorkAllowed() {
			time.Sleep(heartbeatInterval)
			continue
		}
		c.mu.RLock()
		comms := append([]CommunityConfig(nil), c.config.Communities...)
		server := c.config.ServerURL
		generation := c.configGeneration
		c.mu.RUnlock()
		if !cursorConfigSet || generation != sinceGeneration || server != sinceServer {
			// A sequence cursor is meaningful only for one configuration.
			// Resetting it on leave/rejoin prevents a late page from skipping
			// events in a newly joined community with the same identifier.
			since = map[string]int64{}
			sinceGeneration = generation
			sinceServer = server
			cursorConfigSet = true
		}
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
		page, err := client.WaitPeerEvents(server, comm.ID, since[comm.ID], c.identity, comm.Secret, hc)
		if err != nil {
			// A missing event page may hide an offline or ban transition.
			// Require a fresh full list before opening another direct link.
			c.invalidatePeerAdmissionForConfig(comm, server, generation)
			time.Sleep(2 * time.Second)
			continue
		}
		c.mu.RLock()
		current := c.communitySnapshotCurrentLocked(comms, server, generation)
		c.mu.RUnlock()
		if !current {
			// The request was signed for an old configuration. In particular,
			// do not advance its cursor before the next iteration resets it.
			continue
		}
		if updatePeerEventCursor(since, comm.ID, page) {
			// The cursor missed events or the server sequence restarted, so the
			// cached list is no longer a sufficient admission proof.
			c.invalidatePeerAdmissionForConfig(comm, server, generation)
			c.refreshPeers()
			continue
		}
		c.applyPeerEventsForConfig(comm, server, generation, page)
	}
}

// applyPeerEvents updates one community's member list from a server push.
// It is the standalone entry point used by focused tests; network loops use
// applyPeerEventsForConfig so they retain the request's configuration snapshot.
func (c *Client) applyPeerEvents(cid string, page client.PeerEventPage) {
	c.mu.RLock()
	comm, joined := c.communityByID(cid)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	if !joined {
		return
	}
	c.applyPeerEventsForConfig(comm, server, generation, page)
}

// applyPeerEventsForConfig folds a push only if the community, server, and
// configuration generation are still the ones used for the request. The
// check and all state updates share c.mu, so leave cannot slip between them.
func (c *Client) applyPeerEventsForConfig(comm CommunityConfig, server string, generation uint64, page client.PeerEventPage) {
	if len(page.Events) == 0 {
		return
	}
	cid := comm.ID
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		// A response already in flight may finish after forgetCommunity or a
		// leave/rejoin. Do not recreate peer or routing state for that scope.
		c.mu.Unlock()
		return
	}
	list := append([]PeerView(nil), c.peers[cid]...)
	var revoked []*session.SecureConn
	knownChanged := false
	profileChanged := false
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
			if sec := c.revokeDirectConnLocked(ev.PeerID, cid); sec != nil {
				revoked = append(revoked, sec)
			}
			if c.removeKnownPeerLocked(cid, ev.PeerID) {
				knownChanged = true
			}
			if misses := c.peerMiss[cid]; misses != nil {
				delete(misses, ev.PeerID)
			}
			continue
		}
		rawName := ev.Name
		name, nameConforming := protocol.SanitizeNickname(rawName)
		ev.Name = name
		if c.notePresenceProfile(ev.PeerID, cid, rawName) {
			profileChanged = true
		}
		c.clearRelayModeLocked(ev.PeerID, cid)
		knownEndpoints := c.knownEndpointsLocked(cid, ev.PeerID)
		found := false
		for i := range list {
			if list[i].PeerID != ev.PeerID {
				continue
			}
			list[i].Endpoint = ev.Endpoint
			list[i].PublicEndpoint = ev.PublicEndpoint
			list[i].PublicIP = ev.PublicIP
			list[i].Name = ev.Name
			list[i].NameHostile = !nameConforming
			list[i].LastSeen = time.Now().Unix()
			list[i].KnownEndpoints = knownEndpoints
			list[i].Version, list[i].Compat, list[i].CompatKnown = peerClaim(ev.Version, ev.Compat)
			found = true
			break
		}
		claimedVersion, claimedCompat, compatKnown := peerClaim(ev.Version, ev.Compat)
		view := PeerView{
			PeerID:         ev.PeerID,
			Endpoint:       ev.Endpoint,
			PublicEndpoint: ev.PublicEndpoint,
			PublicIP:       ev.PublicIP,
			Name:           ev.Name,
			NameHostile:    !nameConforming,
			LastSeen:       time.Now().Unix(),
			Version:        claimedVersion,
			Compat:         claimedCompat,
			CompatKnown:    compatKnown,
			KnownEndpoints: knownEndpoints,
		}
		if !found {
			list = append(list, view)
		}
		if c.noteKnownPeerLocked(cid, view) {
			knownChanged = true
		}
		c.noteKnownMemberLocked(cid, ev.PeerID, time.Now())
	}
	c.peers[cid] = list
	c.reconcileDirectStopLocked(cid, list)
	c.mu.Unlock()
	for _, sec := range revoked {
		sec.Close()
	}
	if knownChanged {
		if err := c.saveKnownPeers(); err != nil {
			log.Printf("save known peers: %v", err)
		}
	}
	if err := c.saveKnownMembers(); err != nil {
		log.Printf("save known members: %v", err)
	}
	if profileChanged {
		c.saveProfiles()
	}
	c.autoConnectCommunity(cid)
}

// refreshPeers asks the server for the current member list. Only a successful
// full list enables new automatic dials; a failed refresh leaves existing P2P
// sessions alive but marks the community's admission cache as stale.
func (c *Client) refreshPeers() {
	if !c.serverWorkAllowed() {
		return
	}
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()

	for _, comm := range comms {
		if c.refreshCommunityPeers(comm, server, generation, 0) {
			c.autoConnectCommunity(comm.ID)
		}
	}
	c.resumePending()
	c.reassignStalled()
}

// admissionRefreshTimeout bounds the member-list reload started by an incoming
// handshake. The dialer waits 5 seconds for the nonce exchange, so this reload
// stays at 2 seconds.
const admissionRefreshTimeout = 2 * time.Second

// admissionRefreshReuse is how long one incoming reload is reused before
// another handshake may ask the server again. It limits a burst of unknown
// peers to one list read per community.
const admissionRefreshReuse = 2 * time.Second

// refreshCommunityPeers replaces one community's member list from the server.
// A zero timeout uses the ordinary peer-list read. The function reports whether
// that fresh list was installed. It does not start outgoing dials.
func (c *Client) refreshCommunityPeers(comm CommunityConfig, server string, generation uint64, timeout time.Duration) bool {
	if !c.serverWorkAllowed() {
		return false
	}
	var list []client.PeerInfo
	var err error
	if timeout > 0 {
		list, err = client.FetchPeersWithin(server, comm.ID, c.identity, comm.Secret, timeout)
	} else {
		list, err = client.FetchPeers(server, comm.ID, c.identity, comm.Secret)
	}
	if err != nil {
		if status, httpErr := client.HTTPStatus(err); httpErr {
			c.noteServerHTTPStatus(status)
		}
		c.invalidatePeerAdmissionForConfig(comm, server, generation)
		return false
	}
	var views []PeerView
	for _, p := range list {
		claimedVersion, claimedCompat, compatKnown := peerClaim(p.Version, p.Compat)
		name, nameConforming := protocol.SanitizeNickname(p.Name)
		views = append(views, PeerView{
			PeerID:         p.PeerID,
			Endpoint:       p.Endpoint,
			PublicEndpoint: p.PublicEndpoint,
			PublicIP:       p.PublicIP,
			Name:           name,
			NameHostile:    !nameConforming,
			LastSeen:       p.LastSeen,
			Version:        claimedVersion,
			Compat:         claimedCompat,
			CompatKnown:    compatKnown,
		})
	}
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		// The request belongs to the configuration snapshot used to sign it.
		// A late response must not restore peers or profiles after leave.
		c.mu.Unlock()
		return false
	}
	if c.peerListOK == nil {
		c.peerListOK = make(map[string]bool)
	}
	// Known endpoints are hints only. The fresh server list above is what
	// authorizes attaching them and opening a new direct connection.
	// One successful list may omit a peer during a short server gap. The
	// previous view is kept for that single miss so a live LAN session stays up.
	views = c.retainRecentPeersLocked(comm.ID, views)
	for i := range views {
		views[i].KnownEndpoints = c.knownEndpointsLocked(comm.ID, views[i].PeerID)
	}
	knownChanged := c.replaceKnownPeersLocked(comm.ID, views)
	profileChanged := false
	for _, p := range list {
		if c.notePresenceProfile(p.PeerID, comm.ID, p.Name) {
			profileChanged = true
		}
	}
	c.peerListOK[comm.ID] = true
	if c.peerListAt == nil {
		c.peerListAt = make(map[string]time.Time)
	}
	c.peerListAt[comm.ID] = time.Now()
	c.noteServerListsReadyLocked(time.Now())
	c.peers[comm.ID] = views
	c.rememberServerEpochLocked(comm.ID, views, time.Now())
	c.clearDirectoryLiveLocked(comm.ID)
	c.reconcileDirectStopLocked(comm.ID, views)
	present := make(map[string]bool, len(views))
	var revoked []*session.SecureConn
	for _, p := range views {
		present[p.PeerID] = true
	}
	// A peer still absent after the grace miss is no longer a member.
	// A leave, kick, or ban arrives as an offline event and closes at once.
	for id := range c.conns {
		if c.linkCommunity[id] == comm.ID && !present[id] {
			if sec := c.revokeDirectConnLocked(id, comm.ID); sec != nil {
				revoked = append(revoked, sec)
			}
		}
	}
	c.mu.Unlock()
	for _, sec := range revoked {
		sec.Close()
	}
	if knownChanged {
		if err := c.saveKnownPeers(); err != nil {
			log.Printf("save known peers: %v", err)
		}
	}
	if err := c.saveKnownMembers(); err != nil {
		log.Printf("save known members: %v", err)
	}
	if err := c.saveDirectoryEpoch(); err != nil {
		log.Printf("save directory epoch: %v", err)
	}
	if profileChanged {
		c.saveProfiles()
	}
	return true
}

// refreshIncomingAdmission reloads one community list before an incoming
// handshake is refused. A peer that has just joined can dial before this
// client has received the join event. Concurrent handshakes share one reload,
// and a reload newer than admissionRefreshReuse is not repeated.
func (c *Client) refreshIncomingAdmission(comm CommunityConfig, server string, generation uint64) {
	c.mu.Lock()
	if c.admissionRefresh == nil {
		c.admissionRefresh = make(map[string]chan struct{})
	}
	if c.admissionRefreshAt == nil {
		c.admissionRefreshAt = make(map[string]time.Time)
	}
	if done := c.admissionRefresh[comm.ID]; done != nil {
		c.mu.Unlock()
		select {
		case <-done:
		case <-time.After(admissionRefreshTimeout):
		}
		return
	}
	if refreshed := c.admissionRefreshAt[comm.ID]; !refreshed.IsZero() && time.Since(refreshed) < admissionRefreshReuse {
		c.mu.Unlock()
		return
	}
	done := make(chan struct{})
	c.admissionRefresh[comm.ID] = done
	c.mu.Unlock()

	c.refreshCommunityPeers(comm, server, generation, admissionRefreshTimeout)

	c.mu.Lock()
	c.admissionRefreshAt[comm.ID] = time.Now()
	delete(c.admissionRefresh, comm.ID)
	c.mu.Unlock()
	close(done)
}

// peerListMissLimit is how many consecutive successful server lists may omit a
// peer before the direct session is closed. The first omission can be a short
// gap on the discovery server; a leave, kick, or ban still closes immediately.
const peerListMissLimit = 2

// retainRecentPeersLocked keeps a peer missing from one successful list when a
// direct session for that community is still open. The caller holds c.mu.
func (c *Client) retainRecentPeersLocked(communityID string, views []PeerView) []PeerView {
	if c.peerMiss == nil {
		c.peerMiss = make(map[string]map[string]int)
	}
	present := make(map[string]bool, len(views))
	for _, view := range views {
		present[view.PeerID] = true
	}
	misses := c.peerMiss[communityID]
	if misses == nil {
		misses = make(map[string]int)
		c.peerMiss[communityID] = misses
	}
	for id := range misses {
		if present[id] {
			delete(misses, id)
		}
	}
	for _, previous := range c.peers[communityID] {
		if previous.PeerID == "" || present[previous.PeerID] {
			continue
		}
		if c.conns[previous.PeerID] == nil || c.linkCommunity[previous.PeerID] != communityID {
			delete(misses, previous.PeerID)
			continue
		}
		misses[previous.PeerID]++
		if misses[previous.PeerID] < peerListMissLimit {
			views = append(views, previous)
			present[previous.PeerID] = true
			continue
		}
		delete(misses, previous.PeerID)
	}
	if len(misses) == 0 {
		delete(c.peerMiss, communityID)
	}
	return views
}

// dialEndpointsForPeer returns fresh private/public endpoints first, followed by
// encrypted-cache hints, without duplicate dials. KnownEndpoints is empty unless
// a fresh server list or event has confirmed the peer.
func dialEndpointsForPeer(peer PeerView) []string {
	candidates := make([]string, 0, 2+len(peer.KnownEndpoints))
	candidates = append(candidates, peer.Endpoint, peer.PublicEndpoint)
	candidates = append(candidates, peer.KnownEndpoints...)
	endpoints := make([]string, 0, len(candidates))
	for _, endpoint := range candidates {
		if endpoint == "" {
			continue
		}
		duplicate := false
		for _, existing := range endpoints {
			if existing == endpoint {
				duplicate = true
				break
			}
		}
		if !duplicate {
			endpoints = append(endpoints, endpoint)
		}
	}
	return endpoints
}

// reconnectClosedPeer starts a new direct dial when an owned session ended and
// the last server list still admits that peer. A stale list waits for refresh.
// A second close within heartbeatInterval keeps the normal dial backoff, so a
// peer that accepts and drops cannot cause a tight reconnect loop.
func (c *Client) reconnectClosedPeer(peerID, communityID string) {
	if peerID == "" || communityID == "" {
		return
	}
	key := communityID + "|" + peerID
	now := time.Now()
	c.mu.Lock()
	if c.directClosedAt == nil {
		c.directClosedAt = make(map[string]time.Time)
	}
	previous := c.directClosedAt[key]
	c.directClosedAt[key] = now
	rapid := !previous.IsZero() && now.Sub(previous) < heartbeatInterval
	if rapid {
		if c.dialRetryAt == nil {
			c.dialRetryAt = make(map[string]time.Time)
		}
		c.dialRetryAt[key] = now.Add(heartbeatInterval)
	}
	allowed := c.newSessionAllowedLocked(peerID, communityID)
	blocked := c.peerIncompatibleLocked(peerID, communityID)
	c.mu.Unlock()
	if rapid || !allowed || blocked {
		return
	}
	c.autoConnectCommunity(communityID)
}

// autoConnectCommunity starts one outgoing connection for each newly online peer.
func (c *Client) autoConnectCommunity(cid string) {
	c.mu.RLock()
	if c.identity == nil || c.config.ServerURL == "" || (!c.peerListOK[cid] && !c.directoryNewSessionsLocked(cid, time.Now())) {
		c.mu.RUnlock()
		return
	}
	comm, joined := c.communityByID(cid)
	server := c.config.ServerURL
	generation := c.configGeneration
	peers := append([]PeerView(nil), c.peers[cid]...)
	c.mu.RUnlock()
	if !joined || comm.Secret == "" {
		return
	}
	for _, peer := range peers {
		// A stable ID ordering makes exactly one endpoint initiate each connection.
		endpoints := c.peerDialEndpoints(peer)
		if peer.PeerID == "" || c.identity.ID > peer.PeerID || len(endpoints) == 0 {
			continue
		}
		key := cid + "|" + peer.PeerID
		c.mu.Lock()
		if !c.communityRequestCurrentLocked(comm, server, generation) || !c.newSessionAllowedLocked(peer.PeerID, cid) || c.peerIncompatibleLocked(peer.PeerID, cid) {
			c.mu.Unlock()
			continue
		}
		if c.conns[peer.PeerID] != nil {
			// A peer has one direct session globally. Another community's
			// session must not be replaced or made to carry this community.
			if c.linkCommunity[peer.PeerID] == cid {
				c.mu.Unlock()
				continue
			}
			c.setRelayModeLocked(peer.PeerID, cid)
			c.mu.Unlock()
			continue
		}
		if c.dialing[key] {
			c.mu.Unlock()
			continue
		}
		if retry := c.dialRetryAt[key]; !retry.IsZero() && time.Now().Before(retry) {
			c.mu.Unlock()
			continue
		}
		c.dialing[key] = true
		c.mu.Unlock()
		go c.connectPeer(comm, peer.PeerID, endpoints, server, key, generation)
	}
}

// connectPeer establishes a direct link, then requests reciprocal dialing for relay fallback.
func (c *Client) connectPeer(comm CommunityConfig, peerID string, endpoints []string, server, key string, generation uint64) {
	cid := comm.ID
	secret := comm.Secret
	defer recoverP2P("connect")
	defer func() {
		c.mu.Lock()
		delete(c.dialing, key)
		c.mu.Unlock()
	}()
	c.mu.RLock()
	current := c.communityRequestCurrentLocked(comm, server, generation)
	allowed := c.newSessionAllowedLocked(peerID, cid)
	blocked := c.peerIncompatibleLocked(peerID, cid)
	c.mu.RUnlock()
	if !current || !allowed || blocked {
		return
	}
	sec, err := client.DialPeerEndpoints(endpoints, secret, c.identity, cid, peerID)
	if err != nil {
		c.mu.Lock()
		if !c.communityRequestCurrentLocked(comm, server, generation) {
			c.mu.Unlock()
			return
		}
		if !c.newSessionAllowedLocked(peerID, cid) {
			// Admission became stale while the dial was in flight. Do not
			// install a session or emit a relay fallback from the old list.
			c.mu.Unlock()
			return
		}
		if client.HandshakeMismatch(err) {
			// The peer answered, but not with this protocol. Retrying the
			// same claim would repeat that failure on every heartbeat.
			c.noteDirectStopLocked(peerID, cid)
			c.mu.Unlock()
			log.Printf("direct connection to %s stopped: incompatible handshake", shortID(peerID))
			return
		}
		healthy := c.noteDialFailureLocked(peerID, cid)
		if !healthy {
			if c.dialRetryAt == nil {
				c.dialRetryAt = make(map[string]time.Time)
			}
			c.dialRetryAt[cid+"|"+peerID] = time.Now().Add(heartbeatInterval)
		}
		listenAddr := c.config.ListenAddr
		c.mu.Unlock()
		if healthy {
			return
		}
		go c.shareProfileWith(peerID, cid, nil, server)
		if !c.serverWorkAllowed() {
			log.Printf("automatic connection to %s failed while the server is unavailable", shortID(peerID))
			return
		}
		if signalErr := client.SendSignal(server, cid, peerID, "DIAL "+advertisedListenAddr(listenAddr), c.identity); signalErr != nil {
			log.Printf("automatic connection to %s failed; relay signal: %v", shortID(peerID), signalErr)
		}
		return
	}
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(comm, server, generation) {
		c.mu.Unlock()
		sec.Close()
		return
	}
	if !c.installAdmittedDirectConnLocked(peerID, cid, sec) {
		c.mu.Unlock()
		sec.Close()
		return
	}
	delete(c.dialRetryAt, cid+"|"+peerID)
	c.mu.Unlock()
	log.Printf("automatic P2P connection established with %s in community %s", shortID(peerID), shortID(cid))
	go c.shareProfileWith(peerID, cid, sec, server)
	go c.sendPendingChatToPeer(peerID)
	go c.resumePending()
	go c.messageLoop(sec, peerID, cid)
}

// connectTarget is one unambiguous peer/community pair resolved for the UI.
type connectTarget struct {
	communityID string
	peerID      string
	endpoints   []string
	secret      string
	community   CommunityConfig
}

// connectTargetLocked resolves exact IDs first and accepts a prefix only when
// it identifies exactly one community and one peer. Mixing matches from
// different rows is refused. The caller holds c.mu for reading.
func (c *Client) connectTargetLocked(community, peer string) (connectTarget, bool) {
	var exactCommunity string
	var communityPrefixes []string
	for id := range c.peers {
		if id == community {
			exactCommunity = id
			continue
		}
		if community != "" && strings.HasPrefix(id, community) {
			communityPrefixes = append(communityPrefixes, id)
		}
	}
	cid := exactCommunity
	if cid == "" {
		if len(communityPrefixes) != 1 {
			return connectTarget{}, false
		}
		cid = communityPrefixes[0]
	}

	var exactPeer PeerView
	exactPeers := 0
	var peerPrefixes []PeerView
	for _, p := range c.peers[cid] {
		if p.PeerID == peer {
			exactPeer = p
			exactPeers++
			continue
		}
		if peer != "" && strings.HasPrefix(p.PeerID, peer) {
			peerPrefixes = append(peerPrefixes, p)
		}
	}
	if exactPeers > 1 {
		return connectTarget{}, false
	}
	chosen := exactPeer
	if exactPeers == 0 {
		if len(peerPrefixes) != 1 {
			return connectTarget{}, false
		}
		chosen = peerPrefixes[0]
	}
	comm, ok := c.communityByID(cid)
	if !ok || comm.Secret == "" {
		return connectTarget{}, false
	}
	return connectTarget{communityID: cid, peerID: chosen.PeerID, endpoints: c.peerDialEndpointsLocked(chosen), secret: comm.Secret, community: comm}, true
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
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// Find one canonical pair; ambiguous prefixes are refused before dialing.
	c.mu.RLock()
	target, ok := c.connectTargetLocked(req.Community, req.Peer)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	if !ok || len(target.endpoints) == 0 || target.secret == "" || target.peerID == "" {
		http.Error(w, "peer or community not found", http.StatusNotFound)
		return
	}
	endpoints, secret, cid, peerID := target.endpoints, target.secret, target.communityID, target.peerID
	c.mu.RLock()
	current := c.communityRequestCurrentLocked(target.community, server, generation)
	allowed := c.newSessionAllowedLocked(peerID, cid)
	c.mu.RUnlock()
	if !current {
		http.Error(w, "community configuration changed", http.StatusConflict)
		return
	}
	if !allowed {
		http.Error(w, "peer list is stale; refresh before connecting", http.StatusConflict)
		return
	}
	c.mu.RLock()
	blocked := c.peerIncompatibleLocked(peerID, cid)
	c.mu.RUnlock()
	if blocked {
		http.Error(w, "peer version is incompatible", http.StatusConflict)
		return
	}
	// try direct
	sec, err := client.DialPeerEndpoints(endpoints, secret, c.identity, cid, peerID)
	if err != nil {
		// A failed replacement dial must not disable an already healthy link.
		c.mu.Lock()
		if !c.communityRequestCurrentLocked(target.community, server, generation) {
			c.mu.Unlock()
			http.Error(w, "community configuration changed", http.StatusConflict)
			return
		}
		if !c.newSessionAllowedLocked(peerID, cid) {
			c.mu.Unlock()
			http.Error(w, "peer list became stale", http.StatusConflict)
			return
		}
		if client.HandshakeMismatch(err) {
			c.noteDirectStopLocked(peerID, cid)
			c.mu.Unlock()
			http.Error(w, "peer version is incompatible", http.StatusConflict)
			return
		}
		healthy := c.noteDialFailureLocked(peerID, cid)
		if !healthy {
			if c.dialRetryAt == nil {
				c.dialRetryAt = make(map[string]time.Time)
			}
			c.dialRetryAt[cid+"|"+peerID] = time.Now().Add(heartbeatInterval)
		}
		listenAddr := c.config.ListenAddr
		c.mu.Unlock()
		if healthy {
			http.Error(w, "peer already connected", http.StatusConflict)
			return
		}
		// fallback: mark as relay mode and signal
		if !c.serverWorkAllowed() {
			http.Error(w, fmt.Sprintf("direct failed (%v); server unavailable", err), http.StatusBadGateway)
			return
		}
		go c.shareProfileWith(peerID, cid, nil, server)
		if signalErr := client.SendSignal(server, cid, peerID, "DIAL "+advertisedListenAddr(listenAddr), c.identity); signalErr != nil {
			http.Error(w, fmt.Sprintf("direct failed (%v); relay signaling failed (%v)", err, signalErr), http.StatusBadGateway)
			return
		}
		fmt.Fprintf(w, "direct failed (%v), switched to relay mode", err)
		return
	}
	c.mu.Lock()
	if !c.communityRequestCurrentLocked(target.community, server, generation) {
		c.mu.Unlock()
		sec.Close()
		http.Error(w, "community configuration changed", http.StatusConflict)
		return
	}
	if !c.installAdmittedDirectConnLocked(peerID, cid, sec) {
		c.mu.Unlock()
		sec.Close()
		http.Error(w, "peer already connected in another community", http.StatusConflict)
		return
	}
	delete(c.dialRetryAt, cid+"|"+peerID)
	c.mu.Unlock()
	go c.shareProfileWith(peerID, cid, sec, server)
	go c.sendPendingChatToPeer(peerID)
	go c.resumePending()
	go c.messageLoop(sec, peerID, cid)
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
