package main

import (
	"encoding/base64"
	"encoding/json"
	"log"
	"time"

	"f2f/internal/client"
	"f2f/internal/files"
	"f2f/internal/protocol"
	"f2f/internal/session"
)

const (
	directoryPresenceType = "DIR_PRESENCE"
	directoryQueryType    = "DIR_QUERY"
	directoryViewType     = "DIR_VIEW"
)

// directoryPresenceMsg is one signed announcement sent to a directory peer.
type directoryPresenceMsg struct {
	CommunityID        string `json:"community_id"`
	PeerID             string `json:"peer_id"`
	Timestamp          int64  `json:"timestamp"`
	Endpoint           string `json:"endpoint"`
	PublicEndpoint     string `json:"public_endpoint,omitempty"`
	Compat             int    `json:"compat"`
	PublicKey          string `json:"public_key"`
	Signature          string `json:"signature"`
	CommunitySignature string `json:"community_signature"`
}

// directoryQueryMsg asks one directory for its current view.
type directoryQueryMsg struct {
	CommunityID string `json:"community_id"`
	Epoch       string `json:"epoch"`
}

// directoryRecord is one peer reported by a directory.
type directoryRecord struct {
	PeerID         string `json:"peer_id"`
	Endpoint       string `json:"endpoint,omitempty"`
	PublicEndpoint string `json:"public_endpoint,omitempty"`
	Compat         int    `json:"compat,omitempty"`
	Vouch          bool   `json:"vouch,omitempty"`
}

// directoryViewMsg is a directory reply. The carrying session already binds
// the sender; the signatures bind the view to the community and the epoch.
type directoryViewMsg struct {
	CommunityID        string            `json:"community_id"`
	PeerID             string            `json:"peer_id"`
	Timestamp          int64             `json:"timestamp"`
	Epoch              string            `json:"epoch"`
	Peers              []directoryRecord `json:"peers"`
	PublicKey          string            `json:"public_key"`
	Signature          string            `json:"signature"`
	CommunitySignature string            `json:"community_signature"`
}

// directoryPresencePayload is the byte string covered by both signatures.
func directoryPresencePayload(msg directoryPresenceMsg) []byte {
	return []byte(msg.Endpoint + "|" + msg.PublicEndpoint + "|" + msg.PublicKey)
}

// directoryViewPayload binds the epoch and the reported peer ids.
func directoryViewPayload(msg directoryViewMsg) []byte {
	ids := make([]byte, 0, len(msg.Epoch)+1+len(msg.Peers)*65)
	ids = append(ids, msg.Epoch...)
	for _, peer := range msg.Peers {
		ids = append(ids, '|')
		ids = append(ids, peer.PeerID...)
		if peer.Vouch {
			ids = append(ids, '+')
		}
	}
	return ids
}

// signDirectoryPresence builds one community-scoped presence announcement.
func (c *Client) signDirectoryPresence(comm CommunityConfig) (directoryPresenceMsg, error) {
	c.mu.RLock()
	endpoint := advertisedListenAddr(c.config.ListenAddr)
	publicEndpoint := c.config.PublicEndpoint
	c.mu.RUnlock()
	ts := time.Now().Unix()
	pub := base64.StdEncoding.EncodeToString(c.identity.PublicKey)
	msg := directoryPresenceMsg{
		CommunityID:    comm.ID,
		PeerID:         c.identity.ID,
		Timestamp:      ts,
		Endpoint:       endpoint,
		PublicEndpoint: publicEndpoint,
		Compat:         protocol.Compat,
		PublicKey:      pub,
	}
	payload := directoryPresencePayload(msg)
	msg.Signature = base64.StdEncoding.EncodeToString(c.identity.Sign(comm.ID, c.identity.ID, ts, payload))
	key, err := protocol.DeriveCommunityKey(comm.ID, comm.Secret)
	if err != nil {
		return directoryPresenceMsg{}, err
	}
	msg.CommunitySignature = base64.StdEncoding.EncodeToString(key.Sign(comm.ID, c.identity.ID, ts, payload))
	return msg, nil
}

// verifyDirectoryPresence checks both signatures and the announced identity.
func verifyDirectoryPresence(msg directoryPresenceMsg, communityID, peerID, secret string) bool {
	if msg.CommunityID != communityID || msg.PeerID != peerID {
		return false
	}
	if !protocol.ValidPresenceEndpoint(msg.Endpoint) || !protocol.ValidPresenceEndpoint(msg.PublicEndpoint) {
		return false
	}
	pub, err := client.VerifyPeerKey(peerID, msg.PublicKey)
	if err != nil {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(msg.Signature)
	if err != nil {
		return false
	}
	communitySig, err := base64.StdEncoding.DecodeString(msg.CommunitySignature)
	if err != nil {
		return false
	}
	payload := directoryPresencePayload(msg)
	if !protocol.Verify(pub, communityID, peerID, msg.Timestamp, payload, sig) {
		return false
	}
	key, err := protocol.DeriveCommunityKey(communityID, secret)
	if err != nil {
		return false
	}
	return protocol.VerifyCommunity(key.PublicKey, communityID, peerID, msg.Timestamp, payload, communitySig)
}

// handleDirectoryFrame processes one direct directory frame. Relay never carries these frames.
func (c *Client) handleDirectoryFrame(from, communityID, typ string, payload []byte, sec *session.SecureConn) bool {
	switch typ {
	case directoryPresenceType, directoryQueryType, directoryViewType:
	default:
		return false
	}
	if sec == nil || len(payload) == 0 || len(payload) > directoryFrameMax {
		return true
	}
	c.mu.RLock()
	comm, joined := c.communityByID(communityID)
	fallback := c.directoryFallbackLocked(communityID, time.Now())
	c.mu.RUnlock()
	if !joined || !fallback {
		return true
	}
	switch typ {
	case directoryPresenceType:
		c.acceptDirectoryPresence(from, comm, payload)
	case directoryQueryType:
		c.answerDirectoryQuery(from, comm, payload, sec)
	case directoryViewType:
		c.acceptDirectoryView(from, comm, payload)
	}
	return true
}

// acceptDirectoryPresence records a signed announcement received by a directory peer.
func (c *Client) acceptDirectoryPresence(from string, comm CommunityConfig, payload []byte) {
	var msg directoryPresenceMsg
	if json.Unmarshal(payload, &msg) != nil || !verifyDirectoryPresence(msg, comm.ID, from, comm.Secret) {
		return
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.directoryFallbackLocked(comm.ID, now) || !c.localDirectoryLocked(comm.ID) {
		return
	}
	inEpoch := c.epochContainsLocked(comm.ID, from)
	if !inEpoch && !c.knownMemberLocked(comm.ID, from, now) {
		return
	}
	c.noteKnownMemberLocked(comm.ID, from, now)
	c.storeDirectoryHeardLocked(comm.ID, from, PeerView{
		PeerID:         from,
		Endpoint:       msg.Endpoint,
		PublicEndpoint: msg.PublicEndpoint,
		LastSeen:       now.Unix(),
		Compat:         protocol.ClipCompat(msg.Compat),
		CompatKnown:    true,
	}, now)
	c.ensureDirectoryPeerVisibleLocked(comm.ID, from, msg.Endpoint, msg.PublicEndpoint)
}

// answerDirectoryQuery replies only when this client is an elected directory.
func (c *Client) answerDirectoryQuery(from string, comm CommunityConfig, payload []byte, sec *session.SecureConn) {
	var query directoryQueryMsg
	if json.Unmarshal(payload, &query) != nil || query.CommunityID != comm.ID {
		return
	}
	now := time.Now()
	c.mu.Lock()
	if !c.directoryFallbackLocked(comm.ID, now) || !c.localDirectoryLocked(comm.ID) {
		c.mu.Unlock()
		return
	}
	if !c.allowDirectoryQueryLocked(comm.ID, from, now) {
		c.mu.Unlock()
		return
	}
	view, err := c.buildDirectoryViewLocked(comm, now)
	c.mu.Unlock()
	if err != nil {
		return
	}
	raw, err := files.Encode(directoryViewType, view)
	if err != nil || len(raw) > directoryFrameMax {
		return
	}
	if err := sec.WriteMessage(raw); err != nil {
		log.Printf("directory reply to %s: %v", shortID(from), err)
	}
}

// acceptDirectoryView folds one elected directory reply into the local view.
func (c *Client) acceptDirectoryView(from string, comm CommunityConfig, payload []byte) {
	var msg directoryViewMsg
	if json.Unmarshal(payload, &msg) != nil || msg.CommunityID != comm.ID || msg.PeerID != from {
		return
	}
	if len(msg.Peers) > directoryRecordMax || !c.verifyDirectoryView(msg, comm) {
		return
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.directoryFallbackLocked(comm.ID, now) || !c.directoryPeerLocked(comm.ID, from) {
		return
	}
	self := ""
	if c.identity != nil {
		self = c.identity.ID
	}
	// A directory that froze a different last list can still report peers.
	// The local epoch remains the admission boundary.
	if c.directoryReplyAt == nil {
		c.directoryReplyAt = make(map[string]map[string]time.Time)
	}
	if c.directoryReplyAt[comm.ID] == nil {
		c.directoryReplyAt[comm.ID] = make(map[string]time.Time)
	}
	if c.directoryVouch == nil {
		c.directoryVouch = make(map[string]map[string]map[string]bool)
	}
	if c.directoryVouch[comm.ID] == nil {
		c.directoryVouch[comm.ID] = make(map[string]map[string]bool)
	}
	vouched := make(map[string]bool)
	for _, record := range msg.Peers {
		if !protocol.ValidPeerIDHash(record.PeerID) || record.PeerID == self {
			continue
		}
		if record.Endpoint != "" && !protocol.ValidPresenceEndpoint(record.Endpoint) {
			continue
		}
		if record.PublicEndpoint != "" && !protocol.ValidPresenceEndpoint(record.PublicEndpoint) {
			continue
		}
		inEpoch := c.epochContainsLocked(comm.ID, record.PeerID)
		if !inEpoch && !record.Vouch {
			continue
		}
		if !inEpoch {
			vouched[record.PeerID] = true
		}
		c.storeDirectoryPresentLocked(comm.ID, record.PeerID, PeerView{
			PeerID:         record.PeerID,
			Endpoint:       record.Endpoint,
			PublicEndpoint: record.PublicEndpoint,
			LastSeen:       now.Unix(),
			Compat:         protocol.ClipCompat(record.Compat),
			CompatKnown:    record.Compat != 0,
		}, now, !inEpoch, from)
		if inEpoch || record.Vouch {
			c.noteKnownMemberLocked(comm.ID, record.PeerID, now)
		}
	}
	c.directoryReplyAt[comm.ID][from] = now
	c.directoryVouch[comm.ID][from] = vouched
	for peerID := range vouched {
		if c.directoryPresenceAdmitsLocked(comm.ID, peerID, now) {
			present := c.directoryPresent[comm.ID][peerID]
			c.ensureDirectoryPeerVisibleLocked(comm.ID, peerID, present.view.Endpoint, present.view.PublicEndpoint)
		}
	}
	for _, record := range msg.Peers {
		if c.epochContainsLocked(comm.ID, record.PeerID) {
			c.ensureDirectoryPeerVisibleLocked(comm.ID, record.PeerID, record.Endpoint, record.PublicEndpoint)
		}
	}
}

// verifyDirectoryView checks the directory peer signatures.
func (c *Client) verifyDirectoryView(msg directoryViewMsg, comm CommunityConfig) bool {
	pub, err := client.VerifyPeerKey(msg.PeerID, msg.PublicKey)
	if err != nil {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(msg.Signature)
	if err != nil {
		return false
	}
	communitySig, err := base64.StdEncoding.DecodeString(msg.CommunitySignature)
	if err != nil {
		return false
	}
	payload := directoryViewPayload(msg)
	if !protocol.Verify(pub, comm.ID, msg.PeerID, msg.Timestamp, payload, sig) {
		return false
	}
	key, err := protocol.DeriveCommunityKey(comm.ID, comm.Secret)
	if err != nil {
		return false
	}
	return protocol.VerifyCommunity(key.PublicKey, comm.ID, msg.PeerID, msg.Timestamp, payload, communitySig)
}

// buildDirectoryViewLocked lists peers this directory currently knows as present.
// The caller holds c.mu.
func (c *Client) buildDirectoryViewLocked(comm CommunityConfig, now time.Time) (directoryViewMsg, error) {
	c.expireDirectoryLocked(now)
	self := ""
	if c.identity != nil {
		self = c.identity.ID
	}
	records := make([]directoryRecord, 0, len(c.directoryHeard[comm.ID])+1)
	endpoint := advertisedListenAddr(c.config.ListenAddr)
	records = append(records, directoryRecord{
		PeerID:         self,
		Endpoint:       endpoint,
		PublicEndpoint: c.config.PublicEndpoint,
		Compat:         protocol.Compat,
	})
	for peerID, heard := range c.directoryHeard[comm.ID] {
		if peerID == self || now.Sub(heard.seen) >= directoryPresenceTTL {
			continue
		}
		inEpoch := c.epochContainsLocked(comm.ID, peerID)
		if !inEpoch && !c.knownMemberLocked(comm.ID, peerID, now) {
			continue
		}
		records = append(records, directoryRecord{
			PeerID:         peerID,
			Endpoint:       heard.view.Endpoint,
			PublicEndpoint: heard.view.PublicEndpoint,
			Compat:         heard.view.Compat,
			Vouch:          !inEpoch,
		})
		if len(records) >= directoryRecordMax {
			break
		}
	}
	ts := now.Unix()
	msg := directoryViewMsg{
		CommunityID: comm.ID,
		PeerID:      self,
		Timestamp:   ts,
		Epoch:       directoryEpochHash(comm.ID, self, c.directoryEpoch[comm.ID]),
		Peers:       records,
		PublicKey:   base64.StdEncoding.EncodeToString(c.identity.PublicKey),
	}
	payload := directoryViewPayload(msg)
	msg.Signature = base64.StdEncoding.EncodeToString(c.identity.Sign(comm.ID, self, ts, payload))
	key, err := protocol.DeriveCommunityKey(comm.ID, comm.Secret)
	if err != nil {
		return directoryViewMsg{}, err
	}
	msg.CommunitySignature = base64.StdEncoding.EncodeToString(key.Sign(comm.ID, self, ts, payload))
	return msg, nil
}

// allowDirectoryQueryLocked bounds directory answers from one peer.
// The caller holds c.mu.
func (c *Client) allowDirectoryQueryLocked(communityID, peerID string, now time.Time) bool {
	if c.directoryQueryAt == nil {
		c.directoryQueryAt = make(map[string]time.Time)
	}
	key := communityID + "|" + peerID
	if previous := c.directoryQueryAt[key]; !previous.IsZero() && now.Sub(previous) < directoryQueryGap {
		return false
	}
	c.directoryQueryAt[key] = now
	return true
}

// storeDirectoryHeardLocked records presence collected by a local directory.
// The caller holds c.mu.
func (c *Client) storeDirectoryHeardLocked(communityID, peerID string, view PeerView, now time.Time) {
	if c.directoryHeard == nil {
		c.directoryHeard = make(map[string]map[string]directoryPresence)
	}
	if c.directoryHeard[communityID] == nil {
		c.directoryHeard[communityID] = make(map[string]directoryPresence)
	}
	if _, exists := c.directoryHeard[communityID][peerID]; !exists && len(c.directoryHeard[communityID]) >= directoryRecordMax {
		return
	}
	c.directoryHeard[communityID][peerID] = directoryPresence{view: view, seen: now}
}

// storeDirectoryPresentLocked records one peer reported by a directory.
// The caller holds c.mu.
func (c *Client) storeDirectoryPresentLocked(communityID, peerID string, view PeerView, now time.Time, vouch bool, from string) {
	if c.directoryPresent == nil {
		c.directoryPresent = make(map[string]map[string]directoryPresence)
	}
	if c.directoryPresent[communityID] == nil {
		c.directoryPresent[communityID] = make(map[string]directoryPresence)
	}
	c.directoryPresent[communityID][peerID] = directoryPresence{view: view, seen: now, vouch: vouch, from: from}
}

// ensureDirectoryPeerVisibleLocked keeps a fallback peer in the chat admission list.
// The caller holds c.mu.
func (c *Client) ensureDirectoryPeerVisibleLocked(communityID, peerID, endpoint, publicEndpoint string) {
	if peerID == "" || (c.identity != nil && peerID == c.identity.ID) {
		return
	}
	list := c.peers[communityID]
	for i := range list {
		if list[i].PeerID != peerID {
			continue
		}
		if endpoint != "" {
			list[i].Endpoint = endpoint
		}
		if publicEndpoint != "" {
			list[i].PublicEndpoint = publicEndpoint
		}
		list[i].LastSeen = time.Now().Unix()
		c.peers[communityID] = list
		return
	}
	c.peers[communityID] = append(list, PeerView{
		PeerID:         peerID,
		Endpoint:       endpoint,
		PublicEndpoint: publicEndpoint,
		LastSeen:       time.Now().Unix(),
		KnownEndpoints: c.knownEndpointsLocked(communityID, peerID),
	})
}

// directoryRound runs the fallback directory while the server is absent.
// It does not close sessions that are already open.
func (c *Client) directoryRound() {
	now := time.Now()
	c.mu.Lock()
	c.expireKnownMembersLocked(now)
	c.expireServerAdmissionLocked(now)
	c.activateDirectoryFallbackLocked(now)
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	c.mu.Unlock()

	membersChanged := false
	for _, comm := range comms {
		if c.directoryContactCommunity(comm, now) {
			membersChanged = true
		}
	}
	if membersChanged {
		if err := c.saveKnownMembers(); err != nil {
			log.Printf("save known members: %v", err)
		}
	}
}

// directoryContactCommunity dials elected directories, then announces and queries.
// LAN hints are tried before the endpoints frozen from the last server list.
func (c *Client) directoryContactCommunity(comm CommunityConfig, now time.Time) bool {
	c.mu.RLock()
	active := c.directoryFallbackLocked(comm.ID, now) && c.directoryNewSessionsLocked(comm.ID, now)
	directories := c.electedDirectoriesLocked(comm.ID)
	type target struct {
		peerID    string
		endpoints []string
		lan       bool
	}
	var targets []target
	for _, peerID := range directories {
		if c.identity != nil && peerID == c.identity.ID {
			continue
		}
		view := c.epochPeerViewLocked(comm.ID, peerID)
		endpoints := c.peerDialEndpointsLocked(view)
		targets = append(targets, target{peerID: peerID, endpoints: endpoints, lan: len(c.lanEndpointsLocked(peerID)) > 0})
	}
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	if !active {
		return false
	}
	// Prefer a directory that already has a local reachability hint.
	for i := 0; i < len(targets); i++ {
		for j := i + 1; j < len(targets); j++ {
			if !targets[i].lan && targets[j].lan {
				targets[i], targets[j] = targets[j], targets[i]
			}
		}
	}
	for _, item := range targets {
		c.mu.RLock()
		connected := c.conns[item.peerID] != nil && c.linkCommunity[item.peerID] == comm.ID
		allowed := c.directorySessionAllowedLocked(item.peerID, comm.ID, time.Now())
		c.mu.RUnlock()
		if connected || !allowed || len(item.endpoints) == 0 {
			continue
		}
		// Either side may dial a directory. Waiting for the lower identity
		// would leave a member unable to announce when its id is higher.
		go c.connectPeer(comm, item.peerID, item.endpoints, server, comm.ID+"|"+item.peerID, generation)
	}
	c.announceDirectoryPresence(comm)
	c.queryDirectoryViews(comm)
	c.dialDirectoryPresent(comm)
	return true
}

// epochPeerViewLocked returns the frozen endpoints for one epoch peer.
// The caller holds c.mu.
func (c *Client) epochPeerViewLocked(communityID, peerID string) PeerView {
	for _, row := range c.directoryEpoch[communityID] {
		if row.PeerID == peerID {
			return PeerView{
				PeerID:         row.PeerID,
				Endpoint:       row.Endpoint,
				PublicEndpoint: row.PublicEndpoint,
				PublicIP:       row.PublicIP,
				Name:           row.Name,
				KnownEndpoints: c.knownEndpointsLocked(communityID, peerID),
			}
		}
	}
	return PeerView{PeerID: peerID, KnownEndpoints: c.knownEndpointsLocked(communityID, peerID)}
}

// announceDirectoryPresence sends this client's signed presence to connected directories.
func (c *Client) announceDirectoryPresence(comm CommunityConfig) {
	msg, err := c.signDirectoryPresence(comm)
	if err != nil {
		return
	}
	raw, err := files.Encode(directoryPresenceType, msg)
	if err != nil {
		return
	}
	c.mu.RLock()
	directories := c.electedDirectoriesLocked(comm.ID)
	type link struct {
		peerID string
		sec    *session.SecureConn
	}
	var links []link
	for _, peerID := range directories {
		if c.identity != nil && peerID == c.identity.ID {
			continue
		}
		if c.linkCommunity[peerID] != comm.ID {
			continue
		}
		if sec := c.conns[peerID]; sec != nil {
			links = append(links, link{peerID: peerID, sec: sec})
		}
	}
	c.mu.RUnlock()
	for _, item := range links {
		if err := item.sec.WriteMessage(raw); err != nil {
			log.Printf("directory presence to %s: %v", shortID(item.peerID), err)
		}
	}
}

// queryDirectoryViews asks each connected directory for its current view.
func (c *Client) queryDirectoryViews(comm CommunityConfig) {
	c.mu.RLock()
	self := ""
	if c.identity != nil {
		self = c.identity.ID
	}
	epoch := directoryEpochHash(comm.ID, self, c.directoryEpoch[comm.ID])
	directories := c.electedDirectoriesLocked(comm.ID)
	localDirectory := c.localDirectoryLocked(comm.ID)
	type link struct {
		peerID string
		sec    *session.SecureConn
	}
	var links []link
	for _, peerID := range directories {
		if peerID == self || c.linkCommunity[peerID] != comm.ID {
			continue
		}
		if sec := c.conns[peerID]; sec != nil {
			links = append(links, link{peerID: peerID, sec: sec})
		}
	}
	c.mu.RUnlock()
	if localDirectory {
		// A local directory already knows the presence it collected.
		c.mu.Lock()
		c.publishLocalDirectoryLocked(comm.ID, time.Now())
		c.mu.Unlock()
	}
	raw, err := files.Encode(directoryQueryType, directoryQueryMsg{CommunityID: comm.ID, Epoch: epoch})
	if err != nil {
		return
	}
	for _, item := range links {
		if err := item.sec.WriteMessage(raw); err != nil {
			log.Printf("directory query to %s: %v", shortID(item.peerID), err)
		}
	}
}

// publishLocalDirectoryLocked copies locally collected presence into the admission view.
// The caller holds c.mu.
func (c *Client) publishLocalDirectoryLocked(communityID string, now time.Time) {
	if c.identity == nil {
		return
	}
	if c.directoryReplyAt == nil {
		c.directoryReplyAt = make(map[string]map[string]time.Time)
	}
	if c.directoryReplyAt[communityID] == nil {
		c.directoryReplyAt[communityID] = make(map[string]time.Time)
	}
	c.directoryReplyAt[communityID][c.identity.ID] = now
	for peerID, heard := range c.directoryHeard[communityID] {
		if now.Sub(heard.seen) >= directoryPresenceTTL {
			continue
		}
		inEpoch := c.epochContainsLocked(communityID, peerID)
		c.storeDirectoryPresentLocked(communityID, peerID, heard.view, heard.seen, !inEpoch, c.identity.ID)
		if inEpoch || c.directoryVouchOKLocked(communityID, peerID, now) || c.localDirectoryLocked(communityID) {
			c.ensureDirectoryPeerVisibleLocked(communityID, peerID, heard.view.Endpoint, heard.view.PublicEndpoint)
		}
	}
}

// dialDirectoryPresent opens direct sessions to peers the directory currently admits.
func (c *Client) dialDirectoryPresent(comm CommunityConfig) {
	c.mu.RLock()
	if c.identity == nil || !c.directoryNewSessionsLocked(comm.ID, time.Now()) {
		c.mu.RUnlock()
		return
	}
	peers := append([]PeerView(nil), c.peers[comm.ID]...)
	server := c.config.ServerURL
	generation := c.configGeneration
	self := c.identity.ID
	c.mu.RUnlock()
	for _, peer := range peers {
		if peer.PeerID == "" || self > peer.PeerID {
			continue
		}
		c.mu.RLock()
		allowed := c.directorySessionAllowedLocked(peer.PeerID, comm.ID, time.Now())
		present := c.directoryPresenceAdmitsLocked(comm.ID, peer.PeerID, time.Now())
		directory := c.directoryPeerLocked(comm.ID, peer.PeerID)
		connected := c.conns[peer.PeerID] != nil
		endpoints := c.peerDialEndpointsLocked(peer)
		c.mu.RUnlock()
		if !allowed || connected || len(endpoints) == 0 {
			continue
		}
		if !present && !directory {
			continue
		}
		go c.connectPeer(comm, peer.PeerID, endpoints, server, comm.ID+"|"+peer.PeerID, generation)
	}
}
