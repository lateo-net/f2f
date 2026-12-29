//go:build linux

package main

import (
	"encoding/base64"
	"log"
	"net/http"
	"strconv"
	"time"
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
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("wallpost-read"), sig, communitySig, pub)
	if !ok {
		return
	}
	if s.store == nil {
		http.Error(w, "wall store", http.StatusInternalServerError)
		return
	}
	c.mu.RLock()
	if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
		c.mu.RUnlock()
		http.Error(w, reason, status)
		return
	}
	banned, err := s.store.IsWallPosterBanned(cid, peerID)
	if err != nil {
		c.mu.RUnlock()
		http.Error(w, "wall store", http.StatusInternalServerError)
		return
	}
	blocked, err := s.store.ListWallBannedPosters(cid)
	if err != nil {
		c.mu.RUnlock()
		http.Error(w, "wall store", http.StatusInternalServerError)
		return
	}
	modOnly, err := s.store.GetSettingE(wallPostSetting(cid), "all")
	if err != nil {
		c.mu.RUnlock()
		http.Error(w, "wall store", http.StatusInternalServerError)
		return
	}
	creator := s.creatorLocked(c, cid)
	c.mu.RUnlock()
	writeHookJSON(w, map[string]any{
		"mod_only":      modOnly == "mod",
		"creator":       creator,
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
	if err := decodeCappedJSON(r, 4096, &req); err != nil || req.CommunityID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	if req.RestorePeer != "" {
		if !validPeerID(req.RestorePeer) || !verifyModSignature(req.CommunityID, req.PeerID, req.PublicKey, req.Signature, req.Timestamp, "wallpost-restore|"+req.RestorePeer) {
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
		if err := s.store.UnbanWallPoster(req.CommunityID, req.RestorePeer); err != nil {
			c.mu.Unlock()
			http.Error(w, "wall store", http.StatusInternalServerError)
			return
		}
		c.mu.Unlock()
		s.clearFailures(clientIP(r), req.CommunityID)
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
	if err := s.store.SetSetting(wallPostSetting(req.CommunityID), mode); err != nil {
		c.mu.Unlock()
		http.Error(w, "wall store", http.StatusInternalServerError)
		return
	}
	c.mu.Unlock()
	s.clearFailures(clientIP(r), req.CommunityID)
	if mode == "mod" {
		log.Printf("wall posts restricted %s", hookShort(req.CommunityID))
	} else {
		log.Printf("wall posts open %s", hookShort(req.CommunityID))
	}
	w.WriteHeader(http.StatusNoContent)
}

// creatorPeer is the persisted current moderator id. The database is
// authoritative even when this process has a loaded community: an in-memory
// creator can be stale after another process transferred the role.
func (s *Server) creatorPeer(cid string) string {
	if s.store != nil {
		id, err := s.store.GetCreator(cid)
		if err != nil {
			return ""
		}
		return id
	}
	s.mu.RLock()
	c := s.communities[cid]
	s.mu.RUnlock()
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.creator
}
