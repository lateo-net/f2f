//go:build linux

package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
	"f2f/internal/version"
)

// presenceTTL is how long (seconds) a peer stays listed without a new heartbeat.
const presenceTTL int64 = 128

// cleanup drops peers and silences that have expired and forgets expired
// community-creation challenges.
func (s *Server) cleanup() {
	for range time.Tick(30 * time.Second) {
		now := time.Now().Unix()
		cutoff := now - presenceTTL
		s.mu.RLock()
		type gone struct {
			c    *Community
			cid  string
			id   string
			seen int64
		}
		var left []gone
		for cid, c := range s.communities {
			c.mu.Lock()
			for id, p := range c.peers {
				if p.LastSeen < cutoff {
					delete(c.peers, id)
					delete(c.signals, id)
					left = append(left, gone{c, cid, id, p.LastSeen})
					s.publishPeerLocked(c, peerEvent{PeerID: id, Online: false})
				}
			}
			for id, until := range c.silenced {
				if until != 0 && until <= now {
					delete(c.silenced, id)
				}
			}
			c.mu.Unlock()
		}
		s.mu.RUnlock()
		s.mu.Lock()
		s.pruneLockoutsLocked(time.Now())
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
		}
		s.cleanupIndexes(s.indexTTLHours)
		s.pruneChallenges(time.Now())
		s.reportIndexPressure(false)
	}
}

type PresenceReq struct {
	CommunityID        string `json:"community_id"`
	CommunitySignature string `json:"community_signature"`
	PeerID             string `json:"peer_id"`
	Endpoint           string `json:"endpoint"`
	PublicEndpoint     string `json:"public_endpoint,omitempty"`
	PublicKey          string `json:"public_key"`
	Name               string `json:"name,omitempty"`
	Version            string `json:"version,omitempty"` // claimed build; not part of the signature
	Timestamp          int64  `json:"timestamp"`
	Signature          string `json:"signature"`
}

// presenceCommunity returns an active community or a private, not-yet-cached
// copy of its persisted public state. The second result says whether the
// community was already active.
func (s *Server) presenceCommunity(cid string) (*Community, bool, error) {
	s.mu.RLock()
	c := s.communities[cid]
	s.mu.RUnlock()
	if c != nil {
		return c, true, nil
	}
	c, err := s.readCommunity(cid)
	return c, false, err
}

// admitPresence admits a heartbeat and publishes a newly loaded community only
// after every check succeeds. If another request activates the community first,
// the existing state is used instead of overwriting its peers or event log.
func (s *Server) admitPresence(c *Community, cid, expectedKey string, next *PeerInfo, cached bool) (*Community, string, bool) {
	if cached {
		reason, ok := s.notePeerAdmitted(c, cid, expectedKey, next)
		return c, reason, ok
	}
	s.mu.Lock()
	if existing := s.communities[cid]; existing != nil {
		s.mu.Unlock()
		// The key was verified against the persisted row. notePeerAdmitted
		// rechecks that this same key is still current, along with ban/cap state.
		reason, ok := s.notePeerAdmitted(existing, cid, expectedKey, next)
		return existing, reason, ok
	}
	reason, ok := s.notePeerAdmitted(c, cid, expectedKey, next)
	if ok {
		if s.communities == nil {
			s.communities = make(map[string]*Community)
		}
		s.communities[cid] = c
	}
	s.mu.Unlock()
	return c, reason, ok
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
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.PeerID) {
		http.Error(w, "invalid community or peer id", http.StatusBadRequest)
		return
	}

	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok || len(sig) != ed25519.SignatureSize {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "bad public key or signature")
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "too many failures")
		return
	}
	name, nameOK := protocol.CleanNickname(req.Name)
	if !nameOK || !protocol.ValidPresenceEndpoint(req.Endpoint) || !protocol.ValidPresenceEndpoint(req.PublicEndpoint) {
		http.Error(w, "pseudonyme ou endpoint refusé", http.StatusBadRequest)
		return
	}
	payload := protocol.PresenceBody(req.Endpoint, req.PublicEndpoint, req.PublicKey, name)
	if !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "invalid signature")
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	// Refuse a disallowed endpoint before loading the community into memory.
	// A rejected heartbeat must not turn an approved database row into an active
	// in-memory community, and the peer is not inserted either way.
	if !s.clientPorts.EndpointAllowed(req.Endpoint) ||
		(req.PublicEndpoint != "" && !s.clientPorts.EndpointAllowed(req.PublicEndpoint)) {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "port not allowed")
		http.Error(w, "port not allowed", http.StatusForbidden)
		return
	}

	// Presence is admission to an already approved community, never creation.
	// A missing stored public key identifies the legacy migration path; the
	// client proves the replacement key with its creator-authorized migration.
	c, cached, err := s.presenceCommunity(req.CommunityID)
	if err != nil {
		if errors.Is(err, storage.ErrCommunityNotFound) {
			// Do not reveal whether an unauthenticated caller guessed an
			// approved community id. An unknown row and a bad community proof
			// have the same authentication failure.
			s.rejectSig(w, r, req.CommunityID)
		} else {
			log.Printf("community %s presence load failed: %v", shortID(req.CommunityID), err)
			http.Error(w, "community unavailable", http.StatusInternalServerError)
		}
		return
	}
	c.mu.RLock()
	communityKey := c.communityKey
	banned := c.banned[req.PeerID]
	c.mu.RUnlock()
	if banned {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "banned")
		http.Error(w, "banned", http.StatusForbidden)
		return
	}
	if communityKey == "" {
		http.Error(w, "community migration required", http.StatusUpgradeRequired)
		return
	}
	communityKeyBytes, err := base64.StdEncoding.DecodeString(communityKey)
	communitySig, sigErr := base64.StdEncoding.DecodeString(req.CommunitySignature)
	if err != nil || sigErr != nil || len(communityKeyBytes) != ed25519.PublicKeySize ||
		!protocol.VerifyCommunity(ed25519.PublicKey(communityKeyBytes), req.CommunityID, req.PeerID, req.Timestamp, payload, communitySig) {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "invalid community signature")
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	c, reason, accepted := s.admitPresence(c, req.CommunityID, communityKey, &PeerInfo{
		PeerID:         req.PeerID,
		Endpoint:       req.Endpoint,
		PublicEndpoint: req.PublicEndpoint,
		PublicIP:       observedPublicIP(r),
		PublicKey:      req.PublicKey,
		Name:           name,
		Version:        claimed,
		LastSeen:       time.Now().Unix(),
		pub:            pub,
	}, cached)
	if !accepted {
		switch reason {
		case "banned":
			s.logRejected(req.PeerID, req.CommunityID, claimed, "banned")
			http.Error(w, "banned", http.StatusForbidden)
		case "silenced":
			s.logRejected(req.PeerID, req.CommunityID, claimed, "silenced")
			http.Error(w, "peer is silenced", http.StatusForbidden)
		case "full":
			s.logRejected(req.PeerID, req.CommunityID, claimed, "community is full")
			http.Error(w, "community is full", http.StatusTooManyRequests)
		case "migration":
			http.Error(w, "community migration required", http.StatusUpgradeRequired)
		default:
			log.Printf("community %s key changed during presence", shortID(req.CommunityID))
			http.Error(w, "community unavailable", http.StatusInternalServerError)
		}
		return
	}
	// Only a fully accepted heartbeat clears earlier authentication failures.
	s.clearFailures(clientIP(r), req.CommunityID)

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
	w.Header().Set(protocol.WallRevHeader, strconv.FormatUint(s.wallRevision(c, req.CommunityID), 10))
	// Active item counts travel with the existing presence heartbeat. They are
	// optional metadata: a storage error simply omits the affected header and
	// the client keeps its previous value instead of failing the presence.
	if s.store != nil && !s.communityItemsDisabled {
		if count, err := s.store.CountCommunityItems(req.CommunityID, protocol.CommunityItemPoll, false); err == nil {
			w.Header().Set(protocol.PollsCountHeader, strconv.Itoa(count))
		}
		if count, err := s.store.CountCommunityItems(req.CommunityID, protocol.CommunityItemIdea, false); err == nil {
			w.Header().Set(protocol.IdeasCountHeader, strconv.Itoa(count))
		}
	}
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

// updatePeerLocked records a heartbeat while the caller holds c.mu for writing.
// It returns whether this is a join and whether the public presence changed.
func updatePeerLocked(c *Community, next *PeerInfo) (joined, changed bool) {
	prev := c.peers[next.PeerID]
	joined = prev == nil
	changed = joined || prev.Endpoint != next.Endpoint || prev.PublicEndpoint != next.PublicEndpoint ||
		prev.PublicIP != next.PublicIP || prev.Name != next.Name || prev.Version != next.Version
	c.peers[next.PeerID] = next
	return joined, changed
}

// announcePeerChangeLocked logs and publishes a presence change while the
// caller holds c.mu. Publishing in the same critical section as the peer update
// keeps event sequence numbers in the order in which state changed.
func (s *Server) announcePeerChangeLocked(c *Community, cid string, next *PeerInfo, joined, changed bool) {
	if !changed {
		return
	}
	if joined {
		log.Printf("peer %s joined %s version %s", shortID(next.PeerID), shortID(cid), next.Version)
	} else {
		log.Printf("peer %s updated in %s version %s", shortID(next.PeerID), shortID(cid), next.Version)
	}
	s.publishPeerLocked(c, peerEvent{
		PeerID:         next.PeerID,
		Endpoint:       next.Endpoint,
		PublicEndpoint: next.PublicEndpoint,
		PublicIP:       next.PublicIP,
		Name:           next.Name,
		Online:         true,
	})
}

// notePeer records a heartbeat. A first sight, a new endpoint, a new
// nickname, or a new version is logged and pushed. A plain heartbeat only refreshes LastSeen.
func (s *Server) notePeer(c *Community, cid string, next *PeerInfo) {
	c.mu.Lock()
	joined, changed := updatePeerLocked(c, next)
	s.announcePeerChangeLocked(c, cid, next, joined, changed)
	c.mu.Unlock()
}

// notePeerAdmitted atomically rechecks admission and records a heartbeat.
// The reason is empty on success; the other values select the HTTP response.
// Keeping the ban, key, and capacity checks in the same critical section as the
// write prevents a concurrent ban, migration, or join from being bypassed.
func (s *Server) notePeerAdmitted(c *Community, cid, expectedKey string, next *PeerInfo) (reason string, ok bool) {
	c.mu.Lock()
	if c.banned[next.PeerID] {
		c.mu.Unlock()
		return "banned", false
	}
	if peerSilencedLocked(c, next.PeerID, time.Now().Unix()) {
		c.mu.Unlock()
		return "silenced", false
	}
	if c.communityKey == "" {
		c.mu.Unlock()
		return "migration", false
	}
	if c.communityKey != expectedKey {
		c.mu.Unlock()
		return "key_changed", false
	}
	now := time.Now().Unix()
	previous, known := c.peers[next.PeerID]
	current := known && peerPresenceCurrent(previous, now)
	if !current && activePeerCountLocked(c, now) >= s.clientLimit() {
		c.mu.Unlock()
		return "full", false
	}
	joined, changed := updatePeerLocked(c, next)
	s.announcePeerChangeLocked(c, cid, next, joined, changed)
	c.mu.Unlock()
	return "", true
}

// publishPeerLocked appends one status change and wakes members waiting on it.
// The caller must hold c.mu for writing. The log keeps the last 32 events so a
// client that was briefly away can catch up.
func (s *Server) publishPeerLocked(c *Community, ev peerEvent) {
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
}

// publishPeer appends a status change when the caller does not already hold
// the community lock. New state transitions should use publishPeerLocked.
func (s *Server) publishPeer(c *Community, ev peerEvent) {
	c.mu.Lock()
	s.publishPeerLocked(c, ev)
	c.mu.Unlock()
}

// peerEventsSince returns events newer than since.
// reset is true when the retained log no longer reaches that cursor, or when
// the server sequence has moved backwards after a restart.
func peerEventsSince(c *Community, since int64) (events []peerEvent, reset bool) {
	if since > c.peerSeq {
		return nil, true
	}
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

// peerEventsHold reports whether /v1/info should tell clients to long-poll.
// A missing flag on an older server is treated as false by the client.
func (s *Server) peerEventsHold() bool {
	return true
}

// writePeerEvents sends the events after since, or an empty page.
func writePeerEvents(w http.ResponseWriter, events []peerEvent, seq int64, reset bool) {
	if events == nil {
		events = []peerEvent{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"events": events, "seq": seq, "reset": reset})
}

// handlePeerEvents is a long poll. It returns as soon as a peer joins, leaves,
// or changes name or endpoint, and after 16 seconds if nothing changed.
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
	communitySigB64 := q.Get("community_signature")
	if cid == "" || peerID == "" || tsStr == "" || sigB64 == "" || pubB64 == "" || communitySigB64 == "" {
		http.Error(w, "missing params", http.StatusBadRequest)
		return
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		http.Error(w, "bad timestamp", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(pubB64, sigB64)
	if !ok || len(sig) != ed25519.SignatureSize {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	communitySig, err := base64.StdEncoding.DecodeString(communitySigB64)
	if err != nil {
		http.Error(w, "bad community signature", http.StatusBadRequest)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("events"), sig, communitySig, pub)
	if !ok {
		return
	}
	if !s.takePeerEventSlot(cid, peerID, clientIP(r)) {
		http.Error(w, "too many event polls", http.StatusTooManyRequests)
		return
	}
	defer s.releasePeerEventSlot(cid, peerID, clientIP(r))

	since := int64(0)
	if rawSince := q.Get("since"); rawSince != "" {
		parsed, err := strconv.ParseInt(rawSince, 10, 64)
		if err != nil || parsed < 0 {
			http.Error(w, "bad since", http.StatusBadRequest)
			return
		}
		since = parsed
	}

	deadline := time.NewTimer(peerEventHold)
	defer deadline.Stop()
	for {
		c.mu.Lock()
		if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
			c.mu.Unlock()
			http.Error(w, reason, status)
			return
		}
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
			// Recheck admission before the final empty page. A ban or leave
			// during the wait must not leave a revoked client polling forever.
			c.mu.Lock()
			if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
				c.mu.Unlock()
				http.Error(w, reason, status)
				return
			}
			// Keep the sequence from the snapshot that produced this empty page.
			// If an event was published after that snapshot, advancing to
			// c.peerSeq now would make the client skip it on the next poll.
			c.mu.Unlock()
			writePeerEvents(w, nil, seq, false)
			return
		case <-r.Context().Done():
			return
		}
	}
}

// maxPeerEventsPerPeer is how many long polls one member may hold in one community.
const maxPeerEventsPerPeer = 1

// maxPeerEventsPerIP is how many long polls one address may hold at once.
const maxPeerEventsPerIP = 16

// takePeerEventSlot reserves one concurrent /v1/peer-events hold.
// One member may hold one poll per community. One address may hold sixteen.
func (s *Server) takePeerEventSlot(cid, peerID, ip string) bool {
	if cid == "" || peerID == "" || ip == "" {
		return false
	}
	key := cid + "\x00" + peerID
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peerEventPeer == nil {
		s.peerEventPeer = map[string]int{}
	}
	if s.peerEventIP == nil {
		s.peerEventIP = map[string]int{}
	}
	if s.peerEventPeer[key] >= maxPeerEventsPerPeer || s.peerEventIP[ip] >= maxPeerEventsPerIP {
		return false
	}
	s.peerEventPeer[key]++
	s.peerEventIP[ip]++
	return true
}

// releasePeerEventSlot frees the hold taken by takePeerEventSlot.
func (s *Server) releasePeerEventSlot(cid, peerID, ip string) {
	key := cid + "\x00" + peerID
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.peerEventPeer[key] > 0 {
		s.peerEventPeer[key]--
		if s.peerEventPeer[key] == 0 {
			delete(s.peerEventPeer, key)
		}
	}
	if s.peerEventIP[ip] > 0 {
		s.peerEventIP[ip]--
		if s.peerEventIP[ip] == 0 {
			delete(s.peerEventIP, ip)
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
	communitySigB64 := q.Get("community_signature")
	if cid == "" || peerID == "" || tsStr == "" || sigB64 == "" || pubB64 == "" || communitySigB64 == "" {
		http.Error(w, "missing params", http.StatusBadRequest)
		return
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		http.Error(w, "bad timestamp", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(pubB64, sigB64)
	if !ok || len(sig) != ed25519.SignatureSize {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	communitySig, err := base64.StdEncoding.DecodeString(communitySigB64)
	if err != nil {
		http.Error(w, "bad community signature", http.StatusBadRequest)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("list"), sig, communitySig, pub)
	if !ok {
		return
	}

	now := time.Now().Unix()
	c.mu.RLock()
	if reason, status := s.admissionErrorLocked(c, peerID, now); status != 0 {
		c.mu.RUnlock()
		http.Error(w, reason, status)
		return
	}
	var list []*PeerInfo
	for id, p := range c.peers {
		if id != peerID && peerPresenceCurrent(p, now) {
			list = append(list, p)
		}
	}
	c.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"peers": list})
}
