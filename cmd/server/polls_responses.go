//go:build linux

package main

import (
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"time"

	"f2f/internal/protocol"
)

// handleCommunityItemResponse records one encrypted vote or reaction. The
// server verifies the signed route and admission, but never decrypts the body.
func (s *Server) handleCommunityItemResponse(w http.ResponseWriter, r *http.Request, kind, responseKind string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !protocol.ValidCommunityItemResponseKind(kind, responseKind) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.allowWrite(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	var req communityItemRequest
	if err := decodeCappedJSON(r, maxCommunityItemRequest, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	raw, err := base64.StdEncoding.DecodeString(req.Body)
	if err != nil || len(raw) == 0 || len(raw) > maxCommunityItemBody {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	payload := protocol.CommunityItemResponsePayload(kind, req.ID, responseKind)
	c, ok := s.authorizeCommunityItemMutation(w, r, kind, payload, &req)
	if !ok {
		return
	}
	log.Printf("community item response received kind=%s response=%s id=%s community=%s peer=%s", kind, responseKind, shortID(req.ID), shortID(req.CommunityID), shortID(req.PeerID))
	err = s.store.SetCommunityItemResponse(req.CommunityID, kind, req.ID, responseKind, req.PeerID, raw, time.Now().Unix())
	c.mu.Unlock()
	if err != nil {
		communityItemHTTPError(w, err)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)
	w.WriteHeader(http.StatusNoContent)
}

// handleListCommunityItemResponses returns opaque votes or reactions for active
// or explicitly requested archived items. Any admitted member may read them so
// their client can decrypt and tally the results.
func (s *Server) handleListCommunityItemResponses(w http.ResponseWriter, r *http.Request, kind, responseKind string, archived bool) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !protocol.ValidCommunityItemResponseKind(kind, responseKind) {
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
	payload := protocol.CommunityItemResponsesPayload(kind, responseKind, archived)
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
	responses, err := s.store.ListCommunityItemResponses(cid, kind, responseKind, archived)
	c.mu.Unlock()
	if err != nil {
		communityItemHTTPError(w, err)
		return
	}
	views := make([]protocol.CommunityItemResponseView, 0, len(responses))
	for _, rec := range responses {
		if !protocol.ValidCommunityItemID(rec.ItemID) || rec.Kind != kind ||
			!protocol.ValidPeerIDHash(rec.PeerID) || len(rec.Body) == 0 || rec.At <= 0 {
			continue
		}
		views = append(views, protocol.CommunityItemResponseView{
			ItemID: rec.ItemID, Kind: rec.Kind, PeerID: rec.PeerID,
			Body: base64.StdEncoding.EncodeToString(rec.Body), At: rec.At,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"responses": views, "count": len(views)})
}
