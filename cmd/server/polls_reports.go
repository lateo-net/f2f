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

// authorizeCommunityItemMutation authenticates one signed report or ignore
// request and returns with the community lock held. The caller must unlock it
// after the storage operation. Admission is checked again under that lock so a
// kick or leave cannot slip between authorization and the write.
func (s *Server) authorizeCommunityItemMutation(w http.ResponseWriter, r *http.Request, kind, payload string, req *communityItemRequest) (*Community, bool) {
	if s.store == nil {
		http.Error(w, "community item store unavailable", http.StatusInternalServerError)
		return nil, false
	}
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.PeerID) ||
		!protocol.ValidCommunityItemKind(kind) || !protocol.ValidCommunityItemID(req.ID) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return nil, false
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return nil, false
	}
	communitySig, err := base64.StdEncoding.DecodeString(req.CommunitySignature)
	if err != nil {
		http.Error(w, "bad community signature", http.StatusBadRequest)
		return nil, false
	}
	c, ok := s.authorizeCommunityRead(w, r, req.CommunityID, req.PeerID, req.Timestamp,
		[]byte(payload), sig, communitySig, pub)
	if !ok {
		return nil, false
	}
	c.mu.Lock()
	if reason, status := s.admissionErrorLocked(c, req.PeerID, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return nil, false
	}
	return c, true
}

// handleCommunityItemReport records a signed report without reading or
// modifying the encrypted item body.
func (s *Server) handleCommunityItemReport(w http.ResponseWriter, r *http.Request, kind string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowWrite(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	var req communityItemRequest
	if err := decodeCappedJSON(r, 16<<10, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	payload := protocol.CommunityItemReportPayload(kind, req.ID)
	c, ok := s.authorizeCommunityItemMutation(w, r, kind, payload, &req)
	if !ok {
		return
	}
	log.Printf("community item report received kind=%s id=%s community=%s peer=%s", kind, shortID(req.ID), shortID(req.CommunityID), shortID(req.PeerID))
	err := s.store.ReportCommunityItem(req.CommunityID, kind, req.ID, req.PeerID, time.Now().Unix())
	c.mu.Unlock()
	if err != nil {
		communityItemHTTPError(w, err)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "saved"})
}

// handleCommunityItemIgnore asks the current moderator to dismiss the reports
// of one item. The item remains available and can be reported again later.
func (s *Server) handleCommunityItemIgnore(w http.ResponseWriter, r *http.Request, kind string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowWrite(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	var req communityItemRequest
	if err := decodeCappedJSON(r, 16<<10, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	payload := protocol.CommunityItemIgnorePayload(kind, req.ID)
	c, ok := s.authorizeCommunityItemMutation(w, r, kind, payload, &req)
	if !ok {
		return
	}
	if s.creatorLocked(c, req.CommunityID) != req.PeerID {
		c.mu.Unlock()
		http.Error(w, "not moderator", http.StatusForbidden)
		return
	}
	log.Printf("community item report ignore received kind=%s id=%s community=%s peer=%s", kind, shortID(req.ID), shortID(req.CommunityID), shortID(req.PeerID))
	err := s.store.ClearCommunityItemReports(req.CommunityID, kind, req.ID, req.PeerID)
	c.mu.Unlock()
	if err != nil {
		communityItemHTTPError(w, err)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ignored"})
}

// handleListCommunityItemReports returns report metadata only to the current
// community moderator. The response never includes an item body or a report
// explanation.
func (s *Server) handleListCommunityItemReports(w http.ResponseWriter, r *http.Request, kind string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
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
	payload := protocol.CommunityItemReportsPayload(kind)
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
	if s.creatorLocked(c, cid) != peerID {
		c.mu.Unlock()
		http.Error(w, "not moderator", http.StatusForbidden)
		return
	}
	reports, err := s.store.ListCommunityItemReports(cid, kind)
	c.mu.Unlock()
	if err != nil {
		communityItemHTTPError(w, err)
		return
	}
	out := make([]protocol.CommunityItemReport, 0, len(reports))
	for _, row := range reports {
		// Do not trust a hand-edited database row to become a wire identifier.
		if !protocol.ValidCommunityItemID(row.ItemID) || row.Kind != kind ||
			!protocol.ValidPeerIDHash(row.PeerID) || row.At <= 0 {
			continue
		}
		out = append(out, row)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"reports": out, "count": len(out)})
}
