//go:build linux

package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"f2f/internal/protocol"
)

// handleCountCommunityItems returns only the active item count for one kind.
// The signed read proves community membership but returns no ciphertext.
func (s *Server) handleCountCommunityItems(w http.ResponseWriter, r *http.Request, kind string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !protocol.ValidCommunityItemKind(kind) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if s.store == nil {
		http.Error(w, "community item store unavailable", http.StatusInternalServerError)
		return
	}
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
	payload := protocol.CommunityItemCountPayload(kind)
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte(payload), sig, communitySig, pub)
	if !ok {
		return
	}
	c.mu.Lock()
	if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	count, err := s.store.CountCommunityItems(cid, kind, false)
	c.mu.Unlock()
	if err != nil {
		communityItemHTTPError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"count": count})
}
