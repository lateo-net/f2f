//go:build linux

package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

type SignalReq struct {
	CommunityID string `json:"community_id"`
	From        string `json:"from"`
	To          string `json:"to"`
	Payload     string `json:"payload"` // base64 opaque
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
	PublicKey   string `json:"public_key"`
}

type SignalMsg struct {
	From    string `json:"from"`
	Payload string `json:"payload"`
	TS      int64  `json:"ts"`
}

const (
	// relayReplayCap bounds the accepted-signature cache in each community.
	relayReplayCap = 4096
	// relayReplayRetention covers the signature freshness window plus margin.
	relayReplayRetention = 10 * time.Minute
)

// relayReplayDuplicate records a new accepted relay signature. The first
// result reports an exact retry; the second reports whether the request may be
// queued. The caller holds c.mu for writing. Old entries are pruned, but a live
// entry is never evicted merely to make room: a saturated cache refuses new
// requests instead of allowing a replay after early eviction.
func relayReplayDuplicate(c *Community, key string, now time.Time) (duplicate, accepted bool) {
	if c.relaySeen == nil {
		c.relaySeen = make(map[string]time.Time)
	}
	cutoff := now.Add(-relayReplayRetention)
	for seenKey, seenAt := range c.relaySeen {
		if seenAt.Before(cutoff) {
			delete(c.relaySeen, seenKey)
		}
	}
	if _, seen := c.relaySeen[key]; seen {
		return true, true
	}
	if len(c.relaySeen) >= relayReplayCap {
		return false, false
	}
	c.relaySeen[key] = now
	return false, true
}

// simple in-memory signal inbox per community per peer
func (s *Server) handleSignal(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		if !s.allowWrite(clientIP(r)) {
			http.Error(w, "rate limit", http.StatusTooManyRequests)
			return
		}
		raw, tooBig, err := readBody(r.Body, maxSignalBody)
		if err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if tooBig {
			http.Error(w, "signal too large", http.StatusRequestEntityTooLarge)
			return
		}
		var req SignalReq
		if json.Unmarshal(raw, &req) != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if !s.checkAuthAllowed(w, r, req.CommunityID) {
			return
		}
		pubBytes, err := base64.StdEncoding.DecodeString(req.PublicKey)
		if err != nil || len(pubBytes) != ed25519.PublicKeySize {
			http.Error(w, "bad public key", http.StatusBadRequest)
			return
		}
		pub := ed25519.PublicKey(pubBytes)
		sig, err := base64.StdEncoding.DecodeString(req.Signature)
		if err != nil {
			http.Error(w, "bad signature", http.StatusBadRequest)
			return
		}
		payload := []byte(req.To + "|" + req.Payload)
		if !signedPeer(pub, req.CommunityID, req.From, req.Timestamp, payload, sig) {
			s.rejectSig(w, r, req.CommunityID)
			return
		}
		c := s.existingCommunity(req.CommunityID)
		if c == nil {
			http.Error(w, "not a member", http.StatusForbidden)
			return
		}
		c.mu.Lock()
		if reason, status := s.admissionErrorLocked(c, req.From, time.Now().Unix()); status != 0 {
			c.mu.Unlock()
			http.Error(w, reason, status)
			return
		}
		now := time.Now()
		if peerSilencedLocked(c, req.From, now.Unix()) {
			c.mu.Unlock()
			http.Error(w, "peer is silenced", http.StatusForbidden)
			return
		}
		recipient, present := c.peers[req.To]
		if req.To == "" || req.To == req.From || !present || !peerPresenceCurrent(recipient, now.Unix()) {
			c.mu.Unlock()
			http.Error(w, "signal recipient is not present", http.StatusNotFound)
			return
		}
		// A captured valid signal remains replayable during the signature
		// freshness window. Remember the exact signature in the same bounded,
		// community-scoped cache as relay writes, and acknowledge a retry without
		// enqueueing it a second time.
		replayKey := "signal\x00" + req.From + "\x00" + strconv.FormatInt(req.Timestamp, 10) + "\x00" + req.Signature
		duplicate, accepted := relayReplayDuplicate(c, replayKey, now)
		if !accepted {
			c.mu.Unlock()
			http.Error(w, "signal replay cache is full", http.StatusTooManyRequests)
			return
		}
		if duplicate {
			c.mu.Unlock()
			s.clearFailures(clientIP(r), req.CommunityID)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c.signals[req.To] = clipSignals(append(c.signals[req.To], SignalMsg{
			From:    req.From,
			Payload: req.Payload,
			TS:      now.Unix(),
		}))
		c.mu.Unlock()
		s.clearFailures(clientIP(r), req.CommunityID)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodGet {
		// Signal payloads and dial-back endpoints are sensitive reads. Use the
		// same peer + derived-community proof + current admission as wall reads.
		q := r.URL.Query()
		cid := q.Get("community_id")
		peerID := q.Get("peer_id")
		ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
		if err != nil {
			http.Error(w, "bad timestamp", http.StatusBadRequest)
			return
		}
		pubBytes, err := base64.StdEncoding.DecodeString(q.Get("public_key"))
		if err != nil || len(pubBytes) != ed25519.PublicKeySize {
			http.Error(w, "bad public key", http.StatusBadRequest)
			return
		}
		sig, err := base64.StdEncoding.DecodeString(q.Get("signature"))
		if err != nil {
			http.Error(w, "bad signature", http.StatusBadRequest)
			return
		}
		communitySig, err := base64.StdEncoding.DecodeString(q.Get("community_signature"))
		if err != nil {
			http.Error(w, "bad community signature", http.StatusBadRequest)
			return
		}
		pub := ed25519.PublicKey(pubBytes)
		c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("signal-poll"), sig, communitySig, pub)
		if !ok {
			return
		}
		c.mu.Lock()
		if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
			c.mu.Unlock()
			http.Error(w, reason, status)
			return
		}
		// A captured poll stays valid during the signature window. Remember
		// the signature before clearing the inbox, so a replay cannot drain
		// messages that arrived after the first read.
		replayKey := "signal-poll\x00" + peerID + "\x00" + strconv.FormatInt(ts, 10) + "\x00" + q.Get("signature")
		duplicate, accepted := relayReplayDuplicate(c, replayKey, time.Now())
		if !accepted {
			c.mu.Unlock()
			http.Error(w, "signal replay cache is full", http.StatusTooManyRequests)
			return
		}
		if duplicate {
			c.mu.Unlock()
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		msgs := c.signals[peerID]
		c.signals[peerID] = nil
		c.mu.Unlock()
		if msgs == nil {
			msgs = []SignalMsg{}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(msgs)
		return
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

// handleRelay queues one encrypted relay frame for a peer.
func (s *Server) handleRelay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowWrite(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	raw, tooBig, err := readBody(r.Body, maxRelayBody)
	if err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if tooBig {
		http.Error(w, "relay too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req struct {
		CommunityID string `json:"community_id"`
		From        string `json:"from"`
		To          string `json:"to"` // empty = broadcast
		Payload     string `json:"payload"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if json.Unmarshal(raw, &req) != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	pubBytes, err := base64.StdEncoding.DecodeString(req.PublicKey)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	pub := ed25519.PublicKey(pubBytes)
	sig, err := base64.StdEncoding.DecodeString(req.Signature)
	if err != nil {
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}
	// The recipient is part of the signed payload, including an empty recipient
	// for broadcast. This prevents retargeting a valid relay request.
	payload := []byte(req.To + "|" + req.Payload)
	if !signedPeer(pub, req.CommunityID, req.From, req.Timestamp, payload, sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	// Fan-out stays the same. The community must already exist from presence.
	c := s.existingCommunity(req.CommunityID)
	if c == nil {
		http.Error(w, "not a member", http.StatusForbidden)
		return
	}
	c.mu.Lock()
	if reason, status := s.admissionErrorLocked(c, req.From, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	now := time.Now()
	if peerSilencedLocked(c, req.From, now.Unix()) {
		c.mu.Unlock()
		http.Error(w, "peer is silenced", http.StatusForbidden)
		return
	}
	if req.To != "" {
		recipient, present := c.peers[req.To]
		if !present || req.To == req.From || !peerPresenceCurrent(recipient, now.Unix()) {
			c.mu.Unlock()
			http.Error(w, "relay recipient is not present", http.StatusNotFound)
			return
		}
	}
	// A retransmitted valid request is acknowledged without enqueueing the
	// frame twice. The signature key is scoped to this community and sender.
	replayKey := req.From + "\x00" + strconv.FormatInt(req.Timestamp, 10) + "\x00" + req.Signature
	duplicate, accepted := relayReplayDuplicate(c, replayKey, now)
	if !accepted {
		c.mu.Unlock()
		http.Error(w, "relay replay cache is full", http.StatusTooManyRequests)
		return
	}
	if duplicate {
		c.mu.Unlock()
		s.clearFailures(clientIP(r), req.CommunityID)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if req.To == "" {
		// Broadcast only to peers whose presence is still current.
		for id, peer := range c.peers {
			if id != req.From && peerPresenceCurrent(peer, now.Unix()) {
				c.signals[id] = clipSignals(append(c.signals[id], SignalMsg{
					From:    req.From,
					Payload: "RELAY " + req.Payload,
					TS:      now.Unix(),
				}))
			}
		}
	} else {
		c.signals[req.To] = clipSignals(append(c.signals[req.To], SignalMsg{
			From:    req.From,
			Payload: "RELAY " + req.Payload,
			TS:      now.Unix(),
		}))
	}
	c.mu.Unlock()
	s.clearFailures(clientIP(r), req.CommunityID)
	w.WriteHeader(http.StatusNoContent)
}
