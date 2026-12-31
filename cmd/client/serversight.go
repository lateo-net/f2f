package main

import (
	"encoding/base64"
	"encoding/json"
	"time"

	"f2f/internal/client"
	"f2f/internal/files"
	"f2f/internal/protocol"
	"f2f/internal/session"
)

const (
	// serverOutageConfirm is how long this client must miss the server before
	// the peer directory may open. A few seconds are not enough.
	serverOutageConfirm = 64 * time.Second
	// serverSightFresh is how recent a peer's own server probe must be to
	// keep this client out of fallback.
	serverSightFresh = 32 * time.Second
	// serverListGrace keeps the last successful server list usable for new
	// sessions while the outage is still being confirmed.
	serverListGrace = 128 * time.Second
	// serverSightAskMax caps how many connected peers one community asks.
	serverSightAskMax = 8
	// serverSightGap is the shortest interval between sight queries or replies
	// for one peer.
	serverSightGap = 8 * time.Second
	// serverSightFrameMax bounds one sight frame.
	serverSightFrameMax  = 1024
	serverSightQueryType = "SERVER_SIGHT"
	serverSightReplyType = "SERVER_SEEN"
)

// serverSightQuery asks one connected peer whether it still reaches the server.
type serverSightQuery struct {
	CommunityID        string `json:"community_id"`
	PeerID             string `json:"peer_id"`
	Timestamp          int64  `json:"timestamp"`
	PublicKey          string `json:"public_key"`
	Signature          string `json:"signature"`
	CommunitySignature string `json:"community_signature"`
}

// serverSightReply reports when the answering peer last completed GET /v1/info.
type serverSightReply struct {
	CommunityID        string `json:"community_id"`
	PeerID             string `json:"peer_id"`
	Timestamp          int64  `json:"timestamp"`
	ServerSeen         int64  `json:"server_seen"`
	PublicKey          string `json:"public_key"`
	Signature          string `json:"signature"`
	CommunitySignature string `json:"community_signature"`
}

// serverOutageStartLocked is the instant from which the 64-second silence is
// measured. A previous success wins over the first failed probe. The caller holds c.mu.
func (c *Client) serverOutageStartLocked() time.Time {
	if !c.serverSeenAt.IsZero() {
		return c.serverSeenAt
	}
	return c.serverOutageSince
}

// serverRescueReadyLocked reports whether the local silence is long enough and
// no connected peer still sees the server. The caller holds c.mu.
func (c *Client) serverRescueReadyLocked(now time.Time) bool {
	start := c.serverOutageStartLocked()
	if start.IsZero() || now.Sub(start) < serverOutageConfirm {
		return false
	}
	return !c.peerSeesServerLocked(now)
}

// peerSeesServerLocked reports whether a still-connected peer announced a
// server probe younger than serverSightFresh. The caller holds c.mu.
func (c *Client) peerSeesServerLocked(now time.Time) bool {
	for communityID, peers := range c.serverSight {
		for peerID, seen := range peers {
			if seen.IsZero() || now.Sub(seen) >= serverSightFresh || seen.After(now.Add(time.Minute)) {
				continue
			}
			if c.conns[peerID] == nil || c.linkCommunity[peerID] != communityID {
				continue
			}
			return true
		}
	}
	return false
}

// expireServerAdmissionLocked drops a server list that is too old to admit a
// new session, and drops every list once fallback is confirmed. The caller holds c.mu.
func (c *Client) expireServerAdmissionLocked(now time.Time) {
	if c.serverOK {
		return
	}
	rescue := c.serverRescueReadyLocked(now)
	for communityID, ok := range c.peerListOK {
		if !ok {
			continue
		}
		at := c.peerListAt[communityID]
		stale := !at.IsZero() && now.Sub(at) >= serverListGrace
		if rescue || stale {
			c.peerListOK[communityID] = false
		}
	}
}

// askServerSight asks connected peers whether they still reach the server.
// It runs only while this client's own probe is failing.
func (c *Client) askServerSight() {
	c.mu.RLock()
	down := !c.serverOK && !c.serverChecked.IsZero()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	c.mu.RUnlock()
	if !down {
		return
	}
	for _, comm := range comms {
		c.askServerSightCommunity(comm)
	}
}

// askServerSightCommunity sends one signed query to at most eight connected peers.
func (c *Client) askServerSightCommunity(comm CommunityConfig) {
	if comm.ID == "" || comm.Secret == "" || c.identity == nil {
		return
	}
	msg, err := c.signServerSightQuery(comm)
	if err != nil {
		return
	}
	raw, err := files.Encode(serverSightQueryType, msg)
	if err != nil || len(raw) > serverSightFrameMax {
		return
	}
	now := time.Now()
	c.mu.Lock()
	type link struct {
		peerID string
		sec    *session.SecureConn
	}
	var links []link
	for peerID, sec := range c.conns {
		if sec == nil || c.linkCommunity[peerID] != comm.ID {
			continue
		}
		if c.identity != nil && peerID == c.identity.ID {
			continue
		}
		key := comm.ID + "|" + peerID
		if previous := c.serverSightAskAt[key]; !previous.IsZero() && now.Sub(previous) < serverSightGap {
			continue
		}
		if c.serverSightAskAt == nil {
			c.serverSightAskAt = make(map[string]time.Time)
		}
		c.serverSightAskAt[key] = now
		links = append(links, link{peerID: peerID, sec: sec})
		if len(links) >= serverSightAskMax {
			break
		}
	}
	c.mu.Unlock()
	for _, item := range links {
		_ = c.writeDirectMessage(item.peerID, comm.ID, item.sec, raw)
	}
}

// handleServerSightFrame processes a direct sight query or reply. Relay never
// carries these frames. The boolean reports whether typ belongs to this exchange.
func (c *Client) handleServerSightFrame(from, communityID, typ string, payload []byte, sec *session.SecureConn) bool {
	switch typ {
	case serverSightQueryType, serverSightReplyType:
	default:
		return false
	}
	if sec == nil || len(payload) == 0 || len(payload) > serverSightFrameMax {
		return true
	}
	c.mu.RLock()
	comm, joined := c.communityByID(communityID)
	c.mu.RUnlock()
	if !joined {
		return true
	}
	switch typ {
	case serverSightQueryType:
		c.answerServerSight(from, comm, payload, sec)
	case serverSightReplyType:
		c.acceptServerSight(from, comm, payload)
	}
	return true
}

// answerServerSight replies with this client's last successful server probe.
func (c *Client) answerServerSight(from string, comm CommunityConfig, payload []byte, sec *session.SecureConn) {
	var query serverSightQuery
	if json.Unmarshal(payload, &query) != nil || !verifyServerSightQuery(query, comm.ID, from, comm.Secret) {
		return
	}
	now := time.Now()
	c.mu.Lock()
	if !c.allowServerSightReplyLocked(comm.ID, from, now) {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	reply, err := c.signServerSightReply(comm)
	if err != nil {
		return
	}
	raw, err := files.Encode(serverSightReplyType, reply)
	if err != nil || len(raw) > serverSightFrameMax {
		return
	}
	_ = c.writeDirectMessage(from, comm.ID, sec, raw)
}

// acceptServerSight records a signed reply from a still-connected peer.
// A stale or future sighting is ignored. A peer cannot open fallback by
// reporting that it does not see the server.
func (c *Client) acceptServerSight(from string, comm CommunityConfig, payload []byte) {
	var reply serverSightReply
	if json.Unmarshal(payload, &reply) != nil || !verifyServerSightReply(reply, comm.ID, from, comm.Secret) {
		return
	}
	if reply.ServerSeen <= 0 {
		return
	}
	seen := time.Unix(reply.ServerSeen, 0)
	now := time.Now()
	if now.Sub(seen) >= serverSightFresh || seen.After(now.Add(time.Minute)) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conns[from] == nil || c.linkCommunity[from] != comm.ID {
		return
	}
	if c.serverSight == nil {
		c.serverSight = make(map[string]map[string]time.Time)
	}
	if c.serverSight[comm.ID] == nil {
		c.serverSight[comm.ID] = make(map[string]time.Time)
	}
	c.serverSight[comm.ID][from] = seen
}

// allowServerSightReplyLocked bounds replies to one peer. The caller holds c.mu.
func (c *Client) allowServerSightReplyLocked(communityID, peerID string, now time.Time) bool {
	if c.serverSightReplyAt == nil {
		c.serverSightReplyAt = make(map[string]time.Time)
	}
	key := communityID + "|" + peerID
	if previous := c.serverSightReplyAt[key]; !previous.IsZero() && now.Sub(previous) < serverSightGap {
		return false
	}
	c.serverSightReplyAt[key] = now
	return true
}

// signServerSightQuery builds one community-scoped sight query.
func (c *Client) signServerSightQuery(comm CommunityConfig) (serverSightQuery, error) {
	ts := time.Now().Unix()
	msg := serverSightQuery{
		CommunityID: comm.ID,
		PeerID:      c.identity.ID,
		Timestamp:   ts,
		PublicKey:   base64.StdEncoding.EncodeToString(c.identity.PublicKey),
	}
	payload := []byte(msg.CommunityID)
	msg.Signature = base64.StdEncoding.EncodeToString(c.identity.Sign(comm.ID, c.identity.ID, ts, payload))
	key, err := protocol.DeriveCommunityKey(comm.ID, comm.Secret)
	if err != nil {
		return serverSightQuery{}, err
	}
	msg.CommunitySignature = base64.StdEncoding.EncodeToString(key.Sign(comm.ID, c.identity.ID, ts, payload))
	return msg, nil
}

// signServerSightReply builds one community-scoped sight reply.
func (c *Client) signServerSightReply(comm CommunityConfig) (serverSightReply, error) {
	c.mu.RLock()
	seen := c.serverSeenAt
	c.mu.RUnlock()
	ts := time.Now().Unix()
	msg := serverSightReply{
		CommunityID: comm.ID,
		PeerID:      c.identity.ID,
		Timestamp:   ts,
		PublicKey:   base64.StdEncoding.EncodeToString(c.identity.PublicKey),
	}
	if !seen.IsZero() {
		msg.ServerSeen = seen.Unix()
	}
	payload := serverSightReplyPayload(msg)
	msg.Signature = base64.StdEncoding.EncodeToString(c.identity.Sign(comm.ID, c.identity.ID, ts, payload))
	key, err := protocol.DeriveCommunityKey(comm.ID, comm.Secret)
	if err != nil {
		return serverSightReply{}, err
	}
	msg.CommunitySignature = base64.StdEncoding.EncodeToString(key.Sign(comm.ID, c.identity.ID, ts, payload))
	return msg, nil
}

// serverSightReplyPayload binds the announced probe time.
func serverSightReplyPayload(msg serverSightReply) []byte {
	return []byte(msg.CommunityID + "|" + formatSightSeen(msg.ServerSeen))
}

// formatSightSeen renders the announced probe time for the signature payload.
func formatSightSeen(seen int64) string {
	return time.Unix(seen, 0).UTC().Format(time.RFC3339)
}

// verifyServerSightQuery checks both signatures on a sight query.
func verifyServerSightQuery(msg serverSightQuery, communityID, peerID, secret string) bool {
	if msg.CommunityID != communityID || msg.PeerID != peerID {
		return false
	}
	return verifyServerSight(msg.PublicKey, msg.Signature, msg.CommunitySignature, communityID, peerID, secret, msg.Timestamp, []byte(msg.CommunityID))
}

// verifyServerSightReply checks both signatures on a sight reply.
func verifyServerSightReply(msg serverSightReply, communityID, peerID, secret string) bool {
	if msg.CommunityID != communityID || msg.PeerID != peerID {
		return false
	}
	return verifyServerSight(msg.PublicKey, msg.Signature, msg.CommunitySignature, communityID, peerID, secret, msg.Timestamp, serverSightReplyPayload(msg))
}

// verifyServerSight checks the peer key and both signatures.
func verifyServerSight(publicKey, signature, communitySignature, communityID, peerID, secret string, ts int64, payload []byte) bool {
	pub, err := client.VerifyPeerKey(peerID, publicKey)
	if err != nil {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return false
	}
	communitySig, err := base64.StdEncoding.DecodeString(communitySignature)
	if err != nil {
		return false
	}
	if !protocol.Verify(pub, communityID, peerID, ts, payload, sig) {
		return false
	}
	key, err := protocol.DeriveCommunityKey(communityID, secret)
	if err != nil {
		return false
	}
	return protocol.VerifyCommunity(key.PublicKey, communityID, peerID, ts, payload, communitySig)
}
