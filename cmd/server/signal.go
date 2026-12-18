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
		if !s.admit(w, c, req.From) {
			return
		}
		c.mu.Lock()
		c.signals[req.To] = clipSignals(append(c.signals[req.To], SignalMsg{
			From:    req.From,
			Payload: req.Payload,
			TS:      time.Now().Unix(),
		}))
		c.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodGet {
		// An unknown community has nothing to drain and must not be created.
		q := r.URL.Query()
		cid := q.Get("community_id")
		peerID := q.Get("peer_id")
		s.mu.RLock()
		c, ok := s.communities[cid]
		s.mu.RUnlock()
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]SignalMsg{})
			return
		}
		ts, _ := strconv.ParseInt(q.Get("timestamp"), 10, 64)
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
		pub := ed25519.PublicKey(pubBytes)
		if !s.checkAuthAllowed(w, r, cid) {
			return
		}
		if !signedPeer(pub, cid, peerID, ts, []byte("signal-poll"), sig) {
			s.rejectSig(w, r, cid)
			return
		}
		s.clearFailures(clientIP(r), cid)
		if !s.admit(w, c, peerID) {
			return
		}
		c.mu.Lock()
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
	if !signedPeer(pub, req.CommunityID, req.From, req.Timestamp, []byte(req.Payload), sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	// Fan-out stays the same. The community must already exist from presence.
	c := s.existingCommunity(req.CommunityID)
	if !s.admit(w, c, req.From) {
		return
	}
	c.mu.Lock()
	if req.To != "" {
		if _, present := c.peers[req.To]; !present || req.To == req.From {
			c.mu.Unlock()
			http.Error(w, "relay recipient is not present", http.StatusNotFound)
			return
		}
	}
	if req.To == "" {
		// broadcast to all known peers except sender
		for id := range c.peers {
			if id != req.From {
				c.signals[id] = clipSignals(append(c.signals[id], SignalMsg{
					From:    req.From,
					Payload: "RELAY " + req.Payload,
					TS:      time.Now().Unix(),
				}))
			}
		}
	} else {
		c.signals[req.To] = clipSignals(append(c.signals[req.To], SignalMsg{
			From:    req.From,
			Payload: "RELAY " + req.Payload,
			TS:      time.Now().Unix(),
		}))
	}
	c.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}
