package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
)

// wallPostSetting is the per-community flag "mod" (members cannot publish) or "all".
func wallPostSetting(cid string) string {
	return "wallpost_" + cid
}

// handleWallPost reads or writes who may publish on the encrypted wall.
// GET is signed by any peer. POST is the moderator only.
// Reactions stay allowed either way: the flag only blocks kind msg from other members.
func (s *Server) handleWallPost(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.readWallPost(w, r)
	case http.MethodPost:
		s.writeWallPost(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// readWallPost tells a member whether only the moderator may publish, and who that moderator is.
// The creator id lets a client drop a new post that did not come from the moderator.
func (s *Server) readWallPost(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
	if err != nil || !verifyModSignature(cid, peerID, q.Get("public_key"), q.Get("signature"), ts, "wallpost-read") {
		s.denyMod(w, r, cid)
		return
	}
	if s.store == nil {
		http.Error(w, "wall store", http.StatusInternalServerError)
		return
	}
	banned, err := s.store.IsWallPosterBanned(cid, peerID)
	if err != nil {
		http.Error(w, "wall store", http.StatusInternalServerError)
		return
	}
	blocked, err := s.store.ListWallBannedPosters(cid)
	if err != nil {
		http.Error(w, "wall store", http.StatusInternalServerError)
		return
	}
	writeHookJSON(w, map[string]any{
		"mod_only":      s.store.GetSetting(wallPostSetting(cid), "all") == "mod",
		"creator":       s.creatorPeer(cid),
		"blocked":       banned,
		"blocked_peers": blocked,
	})
}

// writeWallPost stores the moderator's choice. "mod" blocks member posts. "all" is the default.
func (s *Server) writeWallPost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		ModOnly     bool   `json:"mod_only"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
		RestorePeer string `json:"restore_peer"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || req.CommunityID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if req.RestorePeer != "" {
		if !validPeerID(req.RestorePeer) || !verifyModSignature(req.CommunityID, req.PeerID, req.PublicKey, req.Signature, req.Timestamp, "wallpost-restore|"+req.RestorePeer) {
			s.denyMod(w, r, req.CommunityID)
			return
		}
		if !s.moderatorPolicy(w, req.CommunityID, req.PeerID) {
			return
		}
		if err := s.store.UnbanWallPoster(req.CommunityID, req.RestorePeer); err != nil {
			http.Error(w, "wall store", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	mode := "all"
	if req.ModOnly {
		mode = "mod"
	}
	if !verifyModSignature(req.CommunityID, req.PeerID, req.PublicKey, req.Signature, req.Timestamp, "wallpost|"+mode) {
		s.denyMod(w, r, req.CommunityID)
		return
	}
	if !s.moderatorPolicy(w, req.CommunityID, req.PeerID) {
		return
	}
	if err := s.store.SetSetting(wallPostSetting(req.CommunityID), mode); err != nil {
		http.Error(w, "wall store", http.StatusInternalServerError)
		return
	}
	if mode == "mod" {
		log.Printf("wall posts restricted %s", hookShort(req.CommunityID))
	} else {
		log.Printf("wall posts open %s", hookShort(req.CommunityID))
	}
	w.WriteHeader(http.StatusNoContent)
}

// creatorPeer is the current moderator id, from memory or from the database.
func (s *Server) creatorPeer(cid string) string {
	s.mu.RLock()
	c := s.communities[cid]
	s.mu.RUnlock()
	if c != nil {
		c.mu.RLock()
		id := c.creator
		c.mu.RUnlock()
		if id != "" {
			return id
		}
	}
	if s.store == nil {
		return ""
	}
	id, err := s.store.GetCreator(cid)
	if err != nil {
		return ""
	}
	return id
}
