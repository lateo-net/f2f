package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/version"
)

// presenceTTL is how long (seconds) a peer stays listed without a new heartbeat.
const presenceTTL int64 = 128

// cleanup drops peers that have not been seen recently and forgets expired
// community-creation challenges.
func (s *Server) cleanup() {
	for range time.Tick(30 * time.Second) {
		cutoff := time.Now().Unix() - presenceTTL
		s.mu.RLock()
		type gone struct {
			c    *Community
			cid  string
			id   string
			seen int64
		}
		var left []gone
		activeBotPeers := make(map[string]bool)
		for cid, c := range s.communities {
			c.mu.Lock()
			for id, p := range c.peers {
				if p.LastSeen < cutoff {
					delete(c.peers, id)
					left = append(left, gone{c, cid, id, p.LastSeen})
				} else {
					activeBotPeers[id] = true
				}
			}
			c.mu.Unlock()
		}
		s.mu.RUnlock()
		s.mu.Lock()
		for peerID := range s.botGenerationLimit {
			if !activeBotPeers[peerID] {
				delete(s.botGenerationLimit, peerID)
			}
		}
		for _, g := range left {
			key := g.cid + "|" + g.id
			next, keep := indexAskAfterLeave(s.indexAsk[key], g.seen)
			if keep {
				if s.indexAsk == nil {
					s.indexAsk = map[string]indexAsk{}
				}
				s.indexAsk[key] = next
			} else {
				delete(s.indexAsk, key)
			}
		}
		s.mu.Unlock()
		for _, g := range left {
			log.Printf("peer %s left %s (timeout)", shortID(g.id), shortID(g.cid))
			s.publishPeer(g.c, peerEvent{PeerID: g.id, Online: false})
		}
		s.cleanupIndexes(s.indexTTLHours)
		s.pruneChallenges(time.Now())
		s.reportIndexPressure(false)
	}
}

type PresenceReq struct {
	CommunityID string `json:"community_id"`
	PeerID      string `json:"peer_id"`
	Endpoint    string `json:"endpoint"`
	PublicKey   string `json:"public_key"`
	Name        string `json:"name,omitempty"`
	Version     string `json:"version,omitempty"` // claimed build; not part of the signature
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
}

// handlePresence records one signed heartbeat and is the only join path.
func (s *Server) handlePresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw, tooBig, err := readBody(r.Body, maxPresenceBody)
	if err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if tooBig {
		http.Error(w, "presence too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req PresenceReq
	if json.Unmarshal(raw, &req) != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	claimed := version.Clip(req.Version)

	pubBytes, err := base64.StdEncoding.DecodeString(req.PublicKey)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "bad public key")
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	pub := ed25519.PublicKey(pubBytes)

	sig, err := base64.StdEncoding.DecodeString(req.Signature)
	if err != nil {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "bad signature")
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}

	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "too many failures")
		return
	}
	name, nameOK := protocol.CleanNickname(req.Name)
	if !nameOK {
		http.Error(w, "pseudonyme refusé", http.StatusBadRequest)
		return
	}
	payload := protocol.PresenceBody(req.Endpoint, req.PublicKey, name)
	if !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "invalid signature")
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)

	// The advertised port is what other members will dial. When the administrator
	// published ranges, a port outside them is refused before the peer is stored
	// and before a first presence can create the community.
	if !s.clientPorts.EndpointAllowed(req.Endpoint) {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "port not allowed")
		http.Error(w, "port not allowed", http.StatusForbidden)
		return
	}

	c := s.getOrCreate(req.CommunityID)
	c.mu.Lock()
	if c.banned[req.PeerID] {
		c.mu.Unlock()
		s.logRejected(req.PeerID, req.CommunityID, claimed, "banned")
		http.Error(w, "banned", http.StatusForbidden)
		return
	}
	if _, known := c.peers[req.PeerID]; !known && len(c.peers) >= s.clientLimit() {
		c.mu.Unlock()
		s.logRejected(req.PeerID, req.CommunityID, claimed, "community is full")
		http.Error(w, "community is full", http.StatusTooManyRequests)
		return
	}
	if c.creator == "" {
		c.creator = req.PeerID
		s.store.SetCreator(req.CommunityID, req.PeerID)
		log.Printf("community %s creator set to %s", req.CommunityID[:8], req.PeerID[:8])
	}
	c.mu.Unlock()
	s.notePeer(c, req.CommunityID, &PeerInfo{
		PeerID:    req.PeerID,
		Endpoint:  req.Endpoint,
		PublicKey: req.PublicKey,
		Name:      name,
		Version:   claimed,
		LastSeen:  time.Now().Unix(),
		pub:       pub,
	})

	// The version header is the server's own build. A rejected presence never
	// reaches this line. The refresh header asks for this member's index when
	// the stored copy is near expiry, or from time to time when there is none.
	// It does not bypass the index upload limit.
	w.Header().Set(version.Header, version.Current())
	refresh, held := s.indexRefreshValue(c, req.CommunityID, req.PeerID)
	if refresh != "" {
		w.Header().Set(protocol.IndexRefreshHeader, refresh)
	}
	if held {
		w.Header().Set(protocol.IndexHeldHeader, "1")
	}
	// The wall revision and the signal flag let the client skip empty reads.
	// Zero and "0" are real values, so the headers are always set.
	w.Header().Set(protocol.WallRevHeader, strconv.FormatUint(s.wallRevision(c), 10))
	if rev := s.themeCatalogRev(); rev != "" {
		w.Header().Set(protocol.ThemesHeader, rev)
	}
	if s.peerHasSignal(c, req.PeerID) {
		w.Header().Set(protocol.SignalHeader, "1")
	} else {
		w.Header().Set(protocol.SignalHeader, "0")
	}
	w.WriteHeader(http.StatusNoContent)
}

// notePeer records a heartbeat. A first sight, a new endpoint, a new
// nickname, or a new version is logged and pushed. A plain heartbeat only refreshes LastSeen.
func (s *Server) notePeer(c *Community, cid string, next *PeerInfo) {
	c.mu.Lock()
	prev := c.peers[next.PeerID]
	joined := prev == nil
	changed := joined || prev.Endpoint != next.Endpoint || prev.Name != next.Name || prev.Version != next.Version
	c.peers[next.PeerID] = next
	c.mu.Unlock()
	if !changed {
		return
	}
	if joined {
		log.Printf("peer %s joined %s version %s", shortID(next.PeerID), shortID(cid), next.Version)
	} else {
		log.Printf("peer %s updated in %s version %s", shortID(next.PeerID), shortID(cid), next.Version)
	}
	s.publishPeer(c, peerEvent{
		PeerID:   next.PeerID,
		Endpoint: next.Endpoint,
		Name:     next.Name,
		Online:   true,
	})
}

// publishPeer appends one status change and wakes members waiting on it.
// The log keeps the last 32 events so a client that was briefly away can catch up.
func (s *Server) publishPeer(c *Community, ev peerEvent) {
	c.mu.Lock()
	c.peerSeq++
	ev.Seq = c.peerSeq
	c.peerLog = append(c.peerLog, ev)
	if len(c.peerLog) > 32 {
		c.peerLog = c.peerLog[len(c.peerLog)-32:]
	}
	if c.peerWake == nil {
		c.peerWake = make(chan struct{})
	}
	close(c.peerWake)
	c.peerWake = make(chan struct{})
	c.mu.Unlock()
}

// peerEventsSince returns events newer than since.
// reset is true when the retained log no longer reaches that cursor.
func peerEventsSince(c *Community, since int64) (events []peerEvent, reset bool) {
	if len(c.peerLog) == 0 {
		return nil, false
	}
	if since > 0 && c.peerLog[0].Seq > since+1 {
		return nil, true
	}
	for _, ev := range c.peerLog {
		if ev.Seq > since {
			events = append(events, ev)
		}
	}
	return events, false
}

// peerEventHold is how long a dedicated server keeps GET /v1/peer-events open.
const peerEventHold = 16 * time.Second

// peerEventWait is how long this server keeps a peer-event read open.
// Behind the shared-hosting proxy the reply is immediate: one Python
// process often serves one request, and a 20-second wait hides presence.
func (s *Server) peerEventWait() time.Duration {
	if s.proxyFront {
		return 0
	}
	return peerEventHold
}

// peerEventsHold reports whether /v1/info should tell clients to long-poll.
// A missing flag on an older server is treated as false by the client, so
// that client leaves the worker free until this process is replaced.
func (s *Server) peerEventsHold() bool {
	return s.peerEventWait() > 0
}

// writePeerEvents sends the events after since, or an empty page.
func writePeerEvents(w http.ResponseWriter, events []peerEvent, seq int64, reset bool) {
	if events == nil {
		events = []peerEvent{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"events": events, "seq": seq, "reset": reset})
}

// handlePeerEvents is a long poll on a dedicated server. It returns as soon
// as a peer joins, leaves, or changes name or endpoint, and after 20 seconds
// if nothing changed. Behind the shared-hosting proxy it returns at once.
func (s *Server) handlePeerEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	tsStr := q.Get("timestamp")
	sigB64 := q.Get("signature")
	pubB64 := q.Get("public_key")
	if cid == "" || peerID == "" || tsStr == "" || sigB64 == "" || pubB64 == "" {
		http.Error(w, "missing params", http.StatusBadRequest)
		return
	}
	var ts int64
	fmt.Sscanf(tsStr, "%d", &ts)
	pubBytes, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, cid) {
		return
	}
	if !signedPeer(ed25519.PublicKey(pubBytes), cid, peerID, ts, []byte("events"), sig) {
		s.failAuth(w, r, cid)
		return
	}
	s.clearFailures(clientIP(r), cid)
	// An older client polls again as soon as the reply arrives. On one
	// worker that tight loop would hide presence, so the second read
	// inside two seconds is refused and that client waits.
	if s.proxyFront && !s.allowPeerEvents(peerID+"|"+cid) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}

	since := int64(0)
	fmt.Sscanf(q.Get("since"), "%d", &since)
	if since < 0 {
		since = 0
	}

	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if !ok {
		writePeerEvents(w, nil, 0, false)
		return
	}

	wait := s.peerEventWait()
	if wait <= 0 {
		c.mu.Lock()
		events, reset := peerEventsSince(c, since)
		seq := c.peerSeq
		c.mu.Unlock()
		writePeerEvents(w, events, seq, reset)
		return
	}

	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		c.mu.Lock()
		events, reset := peerEventsSince(c, since)
		seq := c.peerSeq
		wake := c.peerWake
		if wake == nil {
			wake = make(chan struct{})
			c.peerWake = wake
		}
		c.mu.Unlock()
		if reset || len(events) > 0 {
			writePeerEvents(w, events, seq, reset)
			return
		}
		select {
		case <-wake:
			continue
		case <-deadline.C:
			writePeerEvents(w, nil, seq, false)
			return
		case <-r.Context().Done():
			return
		}
	}
}

// handlePeers returns the members currently present in one community.
func (s *Server) handlePeers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	tsStr := q.Get("timestamp")
	sigB64 := q.Get("signature")
	pubB64 := q.Get("public_key")

	if cid == "" || peerID == "" || tsStr == "" || sigB64 == "" || pubB64 == "" {
		http.Error(w, "missing params", http.StatusBadRequest)
		return
	}

	var ts int64
	fmt.Sscanf(tsStr, "%d", &ts)

	pubBytes, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil {
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	pub := ed25519.PublicKey(pubBytes)

	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}

	if !s.checkAuthAllowed(w, r, cid) {
		return
	}
	if !signedPeer(pub, cid, peerID, ts, []byte("list"), sig) {
		s.failAuth(w, r, cid)
		return
	}
	s.clearFailures(clientIP(r), cid)

	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if !ok {
		json.NewEncoder(w).Encode(map[string]any{"peers": []any{}})
		return
	}

	c.mu.RLock()
	var list []*PeerInfo
	for id, p := range c.peers {
		if id != peerID {
			list = append(list, p)
		}
	}
	c.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"peers": list})
}
