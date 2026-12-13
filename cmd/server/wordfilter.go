package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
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
	if err != nil || !verifyModSignature(cid, peerID, q.Get("public_key"), q.Get("signature"), ts, "wordfilter-read") {
		s.denyMod(w, r, cid)
		return
	}
	if s.store == nil {
		http.Error(w, "word filter store", http.StatusInternalServerError)
		return
	}
	enabled, override := s.wordFilterView(cid)
	writeHookJSON(w, map[string]any{
		"enabled":  enabled,
		"override": override,
	})
}

// wordFilterView resolves the flag. An explicit on or off wins over the server, either way.
func (s *Server) wordFilterView(cid string) (enabled bool, override string) {
	raw := s.store.GetSetting(wordFilterSetting(cid), "")
	if raw == "on" || raw == "off" {
		override = raw
	}
	enabled = s.filterWords
	if override == "on" {
		enabled = true
	} else if override == "off" {
		enabled = false
	}
	return enabled, override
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
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || req.CommunityID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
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
	if !s.moderatorPolicy(w, req.CommunityID, req.PeerID) {
		return
	}
	if err := s.store.SetSetting(wordFilterSetting(req.CommunityID), mode); err != nil {
		http.Error(w, "word filter store", http.StatusInternalServerError)
		return
	}
	log.Printf("word filter %s %s", mode, hookShort(req.CommunityID))
	w.WriteHeader(http.StatusNoContent)
}
