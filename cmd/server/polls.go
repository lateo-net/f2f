//go:build linux

package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
)

const (
	maxCommunityItemBody    = 64 << 10
	maxCommunityItemRequest = 128 << 10
	maxActiveCommunityItems = 2
)

// communityItemRequest is shared by create and state-change endpoints. Body is
// base64 ciphertext supplied by the client; the server never decodes it into
// plaintext or logs it.
type communityItemRequest struct {
	CommunityID        string `json:"community_id"`
	PeerID             string `json:"peer_id"`
	ID                 string `json:"id"`
	Action             string `json:"action"`
	Body               string `json:"body"`
	Anonymous          bool   `json:"anonymous"`
	Timestamp          int64  `json:"timestamp"`
	Signature          string `json:"signature"`
	PublicKey          string `json:"public_key"`
	CommunitySignature string `json:"community_signature"`
}

// communityItemView hides the creator of an anonymous idea while retaining the
// metadata needed by clients to render and authorize later actions. Mine tells
// only the signed-in creator that the item is theirs, without revealing the
// creator identifier to other members.
func communityItemView(rec protocol.CommunityItem, viewer string) protocol.CommunityItemView {
	creator := rec.Creator
	if rec.Kind == protocol.CommunityItemIdea && rec.Anonymous {
		creator = ""
	}
	return protocol.CommunityItemView{
		ID: rec.ID, Kind: rec.Kind, Creator: creator,
		Body: base64.StdEncoding.EncodeToString(rec.Body), Anonymous: rec.Anonymous,
		Mine: rec.Creator == viewer && viewer != "", CreatedAt: rec.CreatedAt,
		ArchivedAt: rec.ArchivedAt, ReportCount: rec.ReportCount,
	}
}

// communityItemHTTPError maps storage failures without exposing ciphertext or
// internal database details to clients.
func communityItemHTTPError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrCommunityItemActiveLimit):
		http.Error(w, "active item limit reached", http.StatusTooManyRequests)
	case errors.Is(err, storage.ErrCommunityItemNotFound):
		http.Error(w, "community item not found", http.StatusNotFound)
	case errors.Is(err, storage.ErrCommunityItemNotAllowed), errors.Is(err, storage.ErrCommunityItemOwnReport):
		http.Error(w, "not allowed", http.StatusForbidden)
	case errors.Is(err, storage.ErrCommunityItemArchived):
		http.Error(w, "community item is archived", http.StatusConflict)
	case errors.Is(err, storage.ErrCommunityItemResponseLimit):
		http.Error(w, "response limit reached", http.StatusTooManyRequests)
	case errors.Is(err, storage.ErrCommunityNotFound):
		http.Error(w, "not a member", http.StatusForbidden)
	default:
		http.Error(w, "community item unavailable", http.StatusInternalServerError)
	}
}

// handleCreateCommunityItem creates one poll or idea from an admitted member.
// The body is ciphertext supplied by the client and remains opaque to server.
func (s *Server) handleCreateCommunityItem(w http.ResponseWriter, r *http.Request, kind string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.store == nil {
		http.Error(w, "community item store unavailable", http.StatusInternalServerError)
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
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.PeerID) ||
		!protocol.ValidCommunityItemKind(kind) || (kind == protocol.CommunityItemPoll && req.Anonymous) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	raw, err := base64.StdEncoding.DecodeString(req.Body)
	if err != nil || len(raw) == 0 || len(raw) > maxCommunityItemBody {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	payload := protocol.CommunityItemCreatePayload(kind, req.Anonymous, raw)
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	communitySig, err := base64.StdEncoding.DecodeString(req.CommunitySignature)
	if err != nil {
		http.Error(w, "bad community signature", http.StatusBadRequest)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, req.CommunityID, req.PeerID, req.Timestamp,
		[]byte(payload), sig, communitySig, pub)
	if !ok {
		return
	}

	c.mu.Lock()
	if reason, status := s.admissionErrorLocked(c, req.PeerID, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	log.Printf("community item create received kind=%s community=%s peer=%s", kind, shortID(req.CommunityID), shortID(req.PeerID))
	rec, err := s.store.CreateCommunityItem(req.CommunityID, kind, req.PeerID, raw, req.Anonymous, maxActiveCommunityItems)
	c.mu.Unlock()
	if err != nil {
		communityItemHTTPError(w, err)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)
	log.Printf("community item created kind=%s id=%s community=%s peer=%s anonymous=%t", kind, shortID(rec.ID), shortID(req.CommunityID), shortID(req.PeerID), req.Anonymous)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(communityItemView(rec, req.PeerID))
}

// handleListCommunityItems returns active items or, only when explicitly
// requested, archived items. Every read requires fresh signatures and admission.
func (s *Server) handleListCommunityItems(w http.ResponseWriter, r *http.Request, kind string, archived bool) {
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
	payload := protocol.CommunityItemReadPayload(kind, archived)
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
	items, err := s.store.ListCommunityItems(cid, kind, archived)
	c.mu.Unlock()
	if err != nil {
		communityItemHTTPError(w, err)
		return
	}
	views := make([]protocol.CommunityItemView, 0, len(items))
	for _, rec := range items {
		views = append(views, communityItemView(rec, peerID))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"items": views, "count": len(views)})
}

// handleCommunityItemAction archives or deletes one item. The storage
// transaction rechecks creator/moderator rights against persisted state.
func (s *Server) handleCommunityItemAction(w http.ResponseWriter, r *http.Request, kind string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.store == nil {
		http.Error(w, "community item store unavailable", http.StatusInternalServerError)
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
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.PeerID) ||
		!protocol.ValidCommunityItemKind(kind) || !protocol.ValidCommunityItemID(req.ID) ||
		!protocol.ValidCommunityItemAction(req.Action) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	payload := protocol.CommunityItemActionPayload(kind, req.ID, req.Action)
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	communitySig, err := base64.StdEncoding.DecodeString(req.CommunitySignature)
	if err != nil {
		http.Error(w, "bad community signature", http.StatusBadRequest)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, req.CommunityID, req.PeerID, req.Timestamp,
		[]byte(payload), sig, communitySig, pub)
	if !ok {
		return
	}
	c.mu.Lock()
	if reason, status := s.admissionErrorLocked(c, req.PeerID, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	log.Printf("community item action received kind=%s id=%s action=%s community=%s peer=%s", kind, shortID(req.ID), req.Action, shortID(req.CommunityID), shortID(req.PeerID))
	_, err = s.store.SetCommunityItemState(req.CommunityID, kind, req.ID, req.PeerID, req.Action)
	c.mu.Unlock()
	if err != nil {
		communityItemHTTPError(w, err)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)
	w.WriteHeader(http.StatusNoContent)
}
