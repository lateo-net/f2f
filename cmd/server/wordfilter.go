//go:build linux

package main

import (
	"encoding/base64"
	"log"
	"net/http"
	"strconv"
	"time"
)

// wordFilterSetting is the per-community override, "on" or "off".
// An absent value follows the server flag filter_words.
func wordFilterSetting(cid string) string {
	return "wordfilter_" + cid
}

// handleWordFilter reads or writes whether chat word lists apply in one community.
// GET is signed by any peer. POST is the moderator only.
// The server never sees the message: clients apply the lists themselves.
func (s *Server) handleWordFilter(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.readWordFilter(w, r)
	case http.MethodPost:
		s.writeWordFilter(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// readWordFilter tells a member the effective flag and any explicit moderator choice.
// override is empty when the community still follows the server.
func (s *Server) readWordFilter(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
	if err != nil {
		http.Error(w, "bad timestamp", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(q.Get("public_key"), q.Get("signature"))
	if !ok {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	communitySig, err := base64.StdEncoding.DecodeString(q.Get("community_signature"))
	if err != nil {
		http.Error(w, "bad community signature", http.StatusBadRequest)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("wordfilter-read"), sig, communitySig, pub)
	if !ok {
		return
	}
	if s.store == nil {
		http.Error(w, "word filter store", http.StatusInternalServerError)
		return
	}
	c.mu.RLock()
	if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
		c.mu.RUnlock()
		http.Error(w, reason, status)
		return
	}
	enabled, override, err := s.wordFilterView(cid)
	if err != nil {
		c.mu.RUnlock()
		http.Error(w, "word filter store", http.StatusInternalServerError)
		return
	}
	c.mu.RUnlock()
	writeHookJSON(w, map[string]any{
		"enabled":  enabled,
		"override": override,
	})
}

// wordFilterView resolves the flag. An explicit on or off wins over the server, either way.
func (s *Server) wordFilterView(cid string) (enabled bool, override string, err error) {
	raw, err := s.store.GetSettingE(wordFilterSetting(cid), "")
	if err != nil {
		return false, "", err
	}
	if raw == "on" || raw == "off" {
		override = raw
	}
	enabled = s.filterWords
	if override == "on" {
		enabled = true
	} else if override == "off" {
		enabled = false
	}
	return enabled, override, nil
}

// writeWordFilter stores the moderator's choice. The signature covers wordfilter|on or wordfilter|off.
func (s *Server) writeWordFilter(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		Enabled     bool   `json:"enabled"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if err := decodeCappedJSON(r, 4096, &req); err != nil || req.CommunityID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	mode := "off"
	if req.Enabled {
		mode = "on"
	}
	if !verifyModSignature(req.CommunityID, req.PeerID, req.PublicKey, req.Signature, req.Timestamp, "wordfilter|"+mode) {
		s.denyMod(w, r, req.CommunityID)
		return
	}
	c := s.existingCommunity(req.CommunityID)
	if c == nil {
		http.Error(w, "not a current member", http.StatusForbidden)
		return
	}
	c.mu.Lock()
	if reason, status := s.moderatorPolicyLocked(c, req.CommunityID, req.PeerID); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	if err := s.store.SetSetting(wordFilterSetting(req.CommunityID), mode); err != nil {
		c.mu.Unlock()
		http.Error(w, "word filter store", http.StatusInternalServerError)
		return
	}
	c.mu.Unlock()
	s.clearFailures(clientIP(r), req.CommunityID)
	log.Printf("word filter %s %s", mode, hookShort(req.CommunityID))
	w.WriteHeader(http.StatusNoContent)
}
