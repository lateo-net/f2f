package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"f2f/internal/protocol"
)

const (
	// maxVoiceSignalBody bounds one opaque signaling request. The inner
	// protocol applies a tighter plaintext limit after decryption.
	maxVoiceSignalBody int64 = 256 << 10
	// voiceSignalQueueCap keeps a recipient's pending voice control messages
	// bounded without evicting a message needed by an active call.
	voiceSignalQueueCap = protocol.VoiceSignalQueueCap
	// voiceReplayCap bounds accepted-signature cache entries per community.
	voiceReplayCap = 4096
	// voiceReplayRetention covers the signature freshness window and retries.
	voiceReplayRetention = 10 * time.Minute
)

var errVoiceQueueFull = errors.New("voice signal queue is full")

// voiceSignalRequest is the outer, server-visible signaling envelope. Payload
// is base64 ciphertext; the server never needs to decode the inner message.
type voiceSignalRequest struct {
	CommunityID string `json:"community_id"`
	From        string `json:"from"`
	To          string `json:"to"`
	Payload     string `json:"payload"`
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
	PublicKey   string `json:"public_key"`
}

// voiceRoomRequest is a signed join or leave action for the optional roster.
type voiceRoomRequest struct {
	CommunityID string `json:"community_id"`
	PeerID      string `json:"peer_id"`
	Action      string `json:"action"`
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
	PublicKey   string `json:"public_key"`
}

// voiceRoomMember is one public roster entry. No call payload is stored here.
type voiceRoomMember struct {
	PeerID string `json:"peer_id"`
	Joined int64  `json:"joined_at"`
}

// voiceRoomResponse is returned after a roster mutation or read.
type voiceRoomResponse struct {
	Revision uint64            `json:"revision"`
	Members  []voiceRoomMember `json:"members,omitempty"`
}

// voiceMetadataMode returns the effective roster policy, failing closed for an
// invalid or partially initialized test configuration.
func (s *Server) voiceMetadataMode() string {
	mode := s.voiceRoomMetadata
	if mode == "" {
		return protocol.VoiceMetadataHybrid
	}
	if !protocol.ValidVoiceMetadataMode(mode) {
		return protocol.VoiceMetadataClient
	}
	return mode
}

// allowVoiceWrite applies independent address and member budgets. A voice
// caller cannot consume the text signal or relay write budget.
func (s *Server) allowVoiceWrite(ip, member string) bool {
	if !s.allowNamed(&s.voiceWriteLimiter, ip, 4, 48) {
		return false
	}
	if member != "" && !s.allowNamed(&s.voicePeerWriteLimiter, member, 8, 64) {
		return false
	}
	return true
}

// allowVoiceRead bounds short polls and roster reads without using the peer
// event or index read budgets.
func (s *Server) allowVoiceRead(key string) bool {
	return s.allowNamed(&s.voiceReadLimiter, key, 4, 32)
}

// pruneVoiceReplayLocked removes expired replay entries. The caller holds c.mu.
func pruneVoiceReplayLocked(c *Community, now time.Time) {
	cutoff := now.Add(-voiceReplayRetention)
	for key, seenAt := range c.voiceSeen {
		if seenAt.Before(cutoff) {
			delete(c.voiceSeen, key)
		}
	}
}

// voiceReplayDuplicate records a new accepted signature. The second result is
// false when the bounded cache cannot accept another live entry.
func voiceReplayDuplicate(c *Community, key string, now time.Time) (duplicate, accepted bool) {
	if c.voiceSeen == nil {
		c.voiceSeen = make(map[string]time.Time)
	}
	pruneVoiceReplayLocked(c, now)
	if _, exists := c.voiceSeen[key]; exists {
		return true, true
	}
	if len(c.voiceSeen) >= voiceReplayCap {
		return false, false
	}
	c.voiceSeen[key] = now
	return false, true
}

// queueVoiceSignalLocked appends one opaque signal without evicting live voice
// control messages. The replay key names the canonical signed request, so a
// fresh signature may deliberately retransmit the same ciphertext without being
// mistaken for a lost response. The caller holds c.mu for writing.
func queueVoiceSignalLocked(c *Community, from, to, payload string, timestamp int64, signature string, now time.Time) (duplicate bool, err error) {
	if c.voiceSignals == nil {
		c.voiceSignals = make(map[string][]SignalMsg)
	}
	replayKey := "voice\x00" + from + "\x00" + to + "\x00" + strconv.FormatInt(timestamp, 10) + "\x00" + signature
	// Check an existing signature before reporting a full queue, so a lost
	// response can still be retried idempotently.
	pruneVoiceReplayLocked(c, now)
	if _, exists := c.voiceSeen[replayKey]; exists {
		return true, nil
	}
	if len(c.voiceSignals[to]) >= voiceSignalQueueCap {
		return false, errVoiceQueueFull
	}
	duplicate, accepted := voiceReplayDuplicate(c, replayKey, now)
	if !accepted {
		return false, errors.New("voice replay cache is full")
	}
	if duplicate {
		return true, nil
	}
	c.voiceSignals[to] = append(c.voiceSignals[to], SignalMsg{From: from, Payload: payload, TS: now.Unix()})
	return false, nil
}

// handleVoiceSignal serves encrypted voice signaling POSTs and short GET polls.
func (s *Server) handleVoiceSignal(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.handleVoiceSignalPost(w, r)
	case http.MethodGet:
		s.handleVoiceSignalGet(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleVoiceSignalPost authenticates and queues one opaque voice signal.
func (s *Server) handleVoiceSignalPost(w http.ResponseWriter, r *http.Request) {
	if !s.allowVoiceWrite(clientIP(r), "") {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	raw, tooBig, err := readBody(r.Body, maxVoiceSignalBody)
	if err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if tooBig {
		http.Error(w, "voice signal too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req voiceSignalRequest
	if json.Unmarshal(raw, &req) != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.From) ||
		!protocol.ValidPeerIDHash(req.To) || req.Payload == "" {
		http.Error(w, "invalid voice signal", http.StatusBadRequest)
		return
	}
	callID, remainder, found := strings.Cut(req.Payload, ".")
	scope, encoded, scopeFound := strings.Cut(remainder, ".")
	if !found || !scopeFound || !protocol.ValidVoiceCallID(callID) ||
		(scope != protocol.VoiceScopePM && scope != protocol.VoiceScopeRoom) ||
		(scope == protocol.VoiceScopeRoom && callID != protocol.VoiceRoomCallID(req.CommunityID)) {
		http.Error(w, "invalid voice routing metadata", http.StatusBadRequest)
		return
	}
	ciphertext, decodeErr := base64.StdEncoding.DecodeString(encoded)
	if decodeErr != nil || len(ciphertext) == 0 || len(ciphertext) > protocol.VoiceMaxMessageBytes {
		http.Error(w, "invalid voice payload", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok || !signedPeer(pub, req.CommunityID, req.From, req.Timestamp, []byte(req.To+"|"+req.Payload), sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	if !s.allowNamed(&s.voicePeerWriteLimiter, req.From+"|"+req.CommunityID, 8, 64) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	c := s.existingCommunity(req.CommunityID)
	if c == nil {
		http.Error(w, "not a member", http.StatusForbidden)
		return
	}
	now := time.Now()
	c.mu.Lock()
	if reason, status := s.admissionErrorLocked(c, req.From, now.Unix()); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	if req.To == req.From {
		c.mu.Unlock()
		http.Error(w, "voice recipient is not present", http.StatusNotFound)
		return
	}
	recipient, present := c.peers[req.To]
	if !present || !peerPresenceCurrent(recipient, now.Unix()) {
		c.mu.Unlock()
		http.Error(w, "voice recipient is not present", http.StatusNotFound)
		return
	}
	canonicalPayload := callID + "." + scope + "." + base64.StdEncoding.EncodeToString(ciphertext)
	canonicalSignature := base64.StdEncoding.EncodeToString(sig)
	duplicate, queueErr := queueVoiceSignalLocked(c, req.From, req.To, canonicalPayload, req.Timestamp, canonicalSignature, now)
	c.mu.Unlock()
	if queueErr != nil {
		http.Error(w, queueErr.Error(), http.StatusTooManyRequests)
		return
	}
	_ = duplicate // an acknowledged replay has the same successful response
	s.clearFailures(clientIP(r), req.CommunityID)
	w.WriteHeader(http.StatusNoContent)
}

// authorizeVoiceRead validates the peer and derived-community proof for a voice
// read and returns the community and peer identifier.
func (s *Server) authorizeVoiceRead(w http.ResponseWriter, r *http.Request, route string) (*Community, string, bool) {
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	if !protocol.ValidCommunityID(cid) || !protocol.ValidPeerIDHash(peerID) {
		http.Error(w, "invalid community or peer id", http.StatusBadRequest)
		return nil, "", false
	}
	if !s.allowVoiceRead(peerID + "|" + cid) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return nil, "", false
	}
	ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
	if err != nil {
		http.Error(w, "bad timestamp", http.StatusBadRequest)
		return nil, "", false
	}
	pub, sig, ok := parsePeerKey(q.Get("public_key"), q.Get("signature"))
	if !ok {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return nil, "", false
	}
	communitySig, err := base64.StdEncoding.DecodeString(q.Get("community_signature"))
	if err != nil {
		http.Error(w, "bad community signature", http.StatusBadRequest)
		return nil, "", false
	}
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte(route), sig, communitySig, pub)
	if !ok {
		return nil, "", false
	}
	return c, peerID, true
}

// handleVoiceSignalGet drains one recipient's bounded voice inbox.
func (s *Server) handleVoiceSignalGet(w http.ResponseWriter, r *http.Request) {
	c, peerID, ok := s.authorizeVoiceRead(w, r, "voice-signal-poll")
	if !ok {
		return
	}
	c.mu.Lock()
	if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	// A captured poll stays valid during the signature window. Remember the
	// signature before clearing the inbox, so a replay cannot drain messages
	// that arrived after the first read.
	replayKey := "voice-poll\x00" + peerID + "\x00" + r.URL.Query().Get("timestamp") + "\x00" + r.URL.Query().Get("signature")
	duplicate, accepted := voiceReplayDuplicate(c, replayKey, time.Now())
	if !accepted {
		c.mu.Unlock()
		http.Error(w, "voice replay cache is full", http.StatusTooManyRequests)
		return
	}
	if duplicate {
		c.mu.Unlock()
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	messages := c.voiceSignals[peerID]
	c.voiceSignals[peerID] = nil
	c.mu.Unlock()
	if messages == nil {
		messages = []SignalMsg{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(messages)
}

// handleVoiceRoom serves the optional in-memory room roster. Client-only mode
// returns not found and never creates roster state.
func (s *Server) handleVoiceRoom(w http.ResponseWriter, r *http.Request) {
	if s.voiceMetadataMode() == protocol.VoiceMetadataClient {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleVoiceRoomGet(w, r)
	case http.MethodPost:
		s.handleVoiceRoomPost(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleVoiceRoomGet returns only currently present, admitted roster members.
func (s *Server) handleVoiceRoomGet(w http.ResponseWriter, r *http.Request) {
	c, _, ok := s.authorizeVoiceRead(w, r, "voice-room-read")
	if !ok {
		return
	}
	now := time.Now()
	c.mu.Lock()
	pruneVoiceRoomLocked(c, now)
	members := make([]voiceRoomMember, 0, len(c.voiceRoom))
	for peerID, joined := range c.voiceRoom {
		members = append(members, voiceRoomMember{PeerID: peerID, Joined: joined})
	}
	revision := c.voiceRoomRev
	c.mu.Unlock()
	sort.Slice(members, func(i, j int) bool { return members[i].PeerID < members[j].PeerID })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(voiceRoomResponse{Revision: revision, Members: members})
}

// handleVoiceRoomPost joins or leaves the optional server roster. Joins enforce
// the same max_clients boundary as community admission; leaves are idempotent.
func (s *Server) handleVoiceRoomPost(w http.ResponseWriter, r *http.Request) {
	if !s.allowNamed(&s.voiceRoomLimiter, clientIP(r), 4, 48) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	var req voiceRoomRequest
	if err := decodeCappedJSON(r, 8192, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.PeerID) ||
		(req.Action != "join" && req.Action != "leave") {
		http.Error(w, "invalid room request", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok || !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Action), sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	if !s.allowNamed(&s.voicePeerWriteLimiter, req.PeerID+"|"+req.CommunityID, 8, 64) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	c := s.existingCommunity(req.CommunityID)
	if c == nil {
		http.Error(w, "not a member", http.StatusForbidden)
		return
	}
	now := time.Now()
	c.mu.Lock()
	if req.Action == "join" {
		if reason, status := s.admissionErrorLocked(c, req.PeerID, now.Unix()); status != 0 {
			c.mu.Unlock()
			http.Error(w, reason, status)
			return
		}
	}
	pruneVoiceRoomLocked(c, now)
	if c.voiceRoom == nil {
		c.voiceRoom = make(map[string]int64)
	}
	_, exists := c.voiceRoom[req.PeerID]
	if req.Action == "join" && !exists {
		if len(c.voiceRoom) >= protocol.VoiceRoomMaxMembers {
			c.mu.Unlock()
			http.Error(w, "voice room is full", http.StatusTooManyRequests)
			return
		}
		c.voiceRoom[req.PeerID] = now.Unix()
		c.voiceRoomRev++
	} else if req.Action == "leave" && exists {
		delete(c.voiceRoom, req.PeerID)
		c.voiceRoomRev++
	}
	revision := c.voiceRoomRev
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(voiceRoomResponse{Revision: revision})
}

// pruneVoiceRoomLocked removes expired, banned, or silenced roster entries and
// advances the revision so clients can reconcile their local view.
func pruneVoiceRoomLocked(c *Community, now time.Time) {
	for peerID := range c.voiceRoom {
		peer := c.peers[peerID]
		if peer == nil || !peerPresenceCurrent(peer, now.Unix()) || c.banned[peerID] || peerSilencedLocked(c, peerID, now.Unix()) {
			delete(c.voiceRoom, peerID)
			c.voiceRoomRev++
		}
	}
}

// removeVoicePeerLocked revokes all server-side voice state for a departed
// peer. The caller holds c.mu for writing. Queued messages are removed in both
// directions: a kicked peer must not leave authenticated control messages for
// other members to decrypt after its departure.
func removeVoicePeerLocked(c *Community, peerID string) {
	for recipient, messages := range c.voiceSignals {
		kept := make([]SignalMsg, 0, len(messages))
		for _, message := range messages {
			if message.From != peerID {
				kept = append(kept, message)
			}
		}
		if len(kept) == 0 {
			delete(c.voiceSignals, recipient)
		} else {
			c.voiceSignals[recipient] = kept
		}
	}
	// Replay keys contain the sender and recipient as NUL-separated fields.
	// Removing both roles prevents an old request from suppressing a later
	// call after the same peer identity rejoins the community.
	for key := range c.voiceSeen {
		parts := strings.Split(key, "\x00")
		if len(parts) >= 3 && parts[0] == "voice" && (parts[1] == peerID || parts[2] == peerID) {
			delete(c.voiceSeen, key)
		}
		if len(parts) >= 2 && parts[0] == "voice-poll" && parts[1] == peerID {
			delete(c.voiceSeen, key)
		}
	}
	if _, exists := c.voiceRoom[peerID]; exists {
		delete(c.voiceRoom, peerID)
		c.voiceRoomRev++
	}
}
