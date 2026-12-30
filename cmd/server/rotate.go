//go:build linux

package main

import (
	"crypto/ed25519"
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

// maxWallRekeyRequest bounds a moderator wall rewrite. The chain itself is
// already capped; the request also carries hashes and base64 expansion.
const maxWallRekeyRequest = 96 << 20

// maxItemRekeyRequest bounds a moderator rewrite of polls, ideas, and responses.
const maxItemRekeyRequest = 8 << 20

// validCommunityPublicKey reports whether encoded is a canonical Ed25519 key.
func validCommunityPublicKey(encoded string) bool {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	return err == nil && len(raw) == ed25519.PublicKeySize
}

// matchCommunityProof accepts a proof made with the current community key, or
// with the previous key while that grace key is still stored. The matched
// encoded key is returned so admission can recheck the same key.
func matchCommunityProof(current, previous, cid, peerID string, ts int64, payload, sig []byte) (string, bool) {
	if verifyEncodedCommunityKey(current, cid, peerID, ts, payload, sig) {
		return current, true
	}
	if previous != "" && verifyEncodedCommunityKey(previous, cid, peerID, ts, payload, sig) {
		return previous, true
	}
	return "", false
}

// verifyEncodedCommunityKey checks one stored public key against a proof.
func verifyEncodedCommunityKey(encoded, cid, peerID string, ts int64, payload, sig []byte) bool {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return false
	}
	return protocol.VerifyCommunity(ed25519.PublicKey(raw), cid, peerID, ts, payload, sig)
}

// handleRotateCommunity lets the current moderator replace the community
// public key after the 32-day minimum. The previous key stays accepted until
// the following rotation. The rekey blob is opaque ciphertext.
func (s *Server) handleRotateCommunity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CommunityID        string `json:"community_id"`
		CommunityPublicKey string `json:"community_public_key"`
		CommunitySignature string `json:"community_signature"`
		RekeyBlob          string `json:"rekey_blob"`
		Generation         int    `json:"generation"`
		PeerID             string `json:"peer_id"`
		Timestamp          int64  `json:"timestamp"`
		Signature          string `json:"signature"`
		PublicKey          string `json:"public_key"`
	}
	if err := decodeCappedJSON(r, 16<<10, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.PeerID) {
		http.Error(w, "invalid community or peer id", http.StatusBadRequest)
		return
	}
	newKey, err := base64.StdEncoding.DecodeString(req.CommunityPublicKey)
	if err != nil || len(newKey) != ed25519.PublicKeySize {
		http.Error(w, "bad community public key", http.StatusBadRequest)
		return
	}
	canonicalKey := base64.StdEncoding.EncodeToString(newKey)
	rekey, err := base64.StdEncoding.DecodeString(req.RekeyBlob)
	if err != nil || len(rekey) == 0 || len(rekey) > protocol.RekeyBlobMax {
		http.Error(w, "bad rekey blob", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	communitySig, sigErr := base64.StdEncoding.DecodeString(req.CommunitySignature)
	payload := []byte("rotate|" + canonicalKey + "|" + strconv.Itoa(req.Generation) + "|" + req.RekeyBlob)
	if !ok || sigErr != nil || !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, req.CommunityID, req.PeerID, req.Timestamp, payload, sig, communitySig, pub)
	if !ok {
		return
	}
	c.mu.RLock()
	creator := c.creator
	currentKey := c.communityKey
	generation := c.secretGeneration
	c.mu.RUnlock()
	if creator == "" || creator != req.PeerID {
		http.Error(w, "not moderator", http.StatusForbidden)
		return
	}
	// Rotation itself must be proved with the current key. The previous key
	// remains a membership proof, not a right to replace the community key.
	if !verifyEncodedCommunityKey(currentKey, req.CommunityID, req.PeerID, req.Timestamp, payload, communitySig) {
		http.Error(w, "invalid community signature", http.StatusUnauthorized)
		return
	}
	if req.Generation != generation {
		http.Error(w, "community secret rotation conflict", http.StatusConflict)
		return
	}
	if canonicalKey == currentKey {
		http.Error(w, "community key unchanged", http.StatusBadRequest)
		return
	}
	if err := s.store.RotateCommunitySecret(req.CommunityID, req.PeerID, currentKey, canonicalKey, generation, rekey, time.Now().Unix()); err != nil {
		switch {
		case errors.Is(err, storage.ErrCommunityRotateTooSoon):
			http.Error(w, "community secret rotation too soon", http.StatusConflict)
		case errors.Is(err, storage.ErrCommunityRotateConflict), errors.Is(err, storage.ErrCommunityCreatorChanged):
			http.Error(w, "community secret rotation conflict", http.StatusConflict)
		case errors.Is(err, storage.ErrCommunityNotFound):
			http.Error(w, "community not found", http.StatusNotFound)
		default:
			log.Printf("community %s secret rotation failed: %v", shortID(req.CommunityID), err)
			http.Error(w, "could not rotate community", http.StatusInternalServerError)
		}
		return
	}
	c.mu.Lock()
	c.previousCommunityKey = currentKey
	c.communityKey = canonicalKey
	c.secretGeneration = generation + 1
	c.rotatedAt = time.Now().Unix()
	c.rekeyBlob = append([]byte(nil), rekey...)
	c.mu.Unlock()
	log.Printf("community %s secret rotated to generation %d", shortID(req.CommunityID), generation+1)
	w.WriteHeader(http.StatusNoContent)
}

// handleCommunityRekey returns the current generation and the opaque rekey
// blob. A member who still holds the previous secret can open that blob.
func (s *Server) handleCommunityRekey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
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
	communitySig, sigErr := base64.StdEncoding.DecodeString(q.Get("community_signature"))
	if !ok || sigErr != nil {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("rekey"), sig, communitySig, pub)
	if !ok {
		return
	}
	c.mu.RLock()
	generation := c.secretGeneration
	blob := append([]byte(nil), c.rekeyBlob...)
	c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"generation": generation,
		"rekey_blob": base64.StdEncoding.EncodeToString(blob),
	})
}

// handleWallRekey lists every chain row for the moderator, or replaces those
// ciphertexts after a secret rotation. Hidden rows are included so the rebuilt
// hashes still reach the tip.
func (s *Server) handleWallRekey(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.listWallRekey(w, r)
	case http.MethodPost:
		s.postWallRekey(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// listWallRekey returns the full chain, including hidden records, to the moderator.
func (s *Server) listWallRekey(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
	if err != nil {
		http.Error(w, "bad timestamp", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(q.Get("public_key"), q.Get("signature"))
	communitySig, sigErr := base64.StdEncoding.DecodeString(q.Get("community_signature"))
	if !ok || sigErr != nil {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("wall-rekey-read"), sig, communitySig, pub)
	if !ok {
		return
	}
	if !s.requireModeratorCurrentKey(w, c, cid, peerID, ts, []byte("wall-rekey-read"), communitySig) {
		return
	}
	if s.store == nil {
		http.Error(w, "wall unavailable", http.StatusInternalServerError)
		return
	}
	recs, err := s.store.ListAllWallRecords(cid)
	if err != nil {
		log.Printf("wall rekey list %s: %v", shortID(cid), err)
		http.Error(w, "wall unavailable", http.StatusInternalServerError)
		return
	}
	tip, err := s.store.WallTip(cid)
	if err != nil {
		http.Error(w, "wall unavailable", http.StatusInternalServerError)
		return
	}
	legacy, err := s.store.LoadWall(cid)
	if err != nil {
		http.Error(w, "wall unavailable", http.StatusInternalServerError)
		return
	}
	type row struct {
		Hash   string `json:"hash"`
		PeerID string `json:"peer_id"`
		Kind   string `json:"kind"`
		Body   string `json:"body"`
		Hidden bool   `json:"hidden"`
	}
	out := make([]row, 0, len(recs))
	for _, rec := range recs {
		out = append(out, row{
			Hash: rec.Hash, PeerID: rec.PeerID, Kind: rec.Kind,
			Body: base64.StdEncoding.EncodeToString(rec.Body), Hidden: rec.Hidden,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"tip":     tip,
		"legacy":  base64.StdEncoding.EncodeToString(legacy),
		"records": out,
	})
}

// postWallRekey stores replacement ciphertexts and rebuilds the hash chain.
func (s *Server) postWallRekey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CommunityID        string `json:"community_id"`
		CommunitySignature string `json:"community_signature"`
		PeerID             string `json:"peer_id"`
		Timestamp          int64  `json:"timestamp"`
		Signature          string `json:"signature"`
		PublicKey          string `json:"public_key"`
		Tip                string `json:"tip"`
		Legacy             string `json:"legacy"`
		Records            []struct {
			Hash string `json:"hash"`
			Body string `json:"body"`
		} `json:"records"`
	}
	if err := decodeCappedJSON(r, maxWallRekeyRequest, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	communitySig, sigErr := base64.StdEncoding.DecodeString(req.CommunitySignature)
	payload := []byte("wall-rekey|" + req.Tip)
	if !ok || sigErr != nil || !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, req.CommunityID, req.PeerID, req.Timestamp, payload, sig, communitySig, pub)
	if !ok {
		return
	}
	if !s.requireModeratorCurrentKey(w, c, req.CommunityID, req.PeerID, req.Timestamp, payload, communitySig) {
		return
	}
	replacements := make([]storage.WallRekey, 0, len(req.Records))
	var total int64
	for _, rec := range req.Records {
		body, err := base64.StdEncoding.DecodeString(rec.Body)
		if err != nil || len(body) == 0 || len(body) > s.wallRecordLimit() {
			http.Error(w, "bad wall rekey", http.StatusBadRequest)
			return
		}
		total += int64(len(body))
		if total > s.wallChainLimit() {
			http.Error(w, "wall full", http.StatusRequestEntityTooLarge)
			return
		}
		replacements = append(replacements, storage.WallRekey{Hash: rec.Hash, Body: body})
	}
	var legacy []byte
	if req.Legacy != "" {
		var err error
		legacy, err = base64.StdEncoding.DecodeString(req.Legacy)
		if err != nil || len(legacy) > s.wallRecordLimit() {
			http.Error(w, "bad wall rekey", http.StatusBadRequest)
			return
		}
	}
	if err := s.store.ReplaceWallChain(req.CommunityID, req.Tip, replacements, legacy); err != nil {
		http.Error(w, "wall rekey conflict", http.StatusConflict)
		return
	}
	c.mu.Lock()
	if legacy != nil {
		c.wall = append([]byte(nil), legacy...)
	}
	c.wallRev++
	c.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// handleItemRekey lists or replaces poll, idea, and response ciphertexts.
func (s *Server) handleItemRekey(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.listItemRekey(w, r)
	case http.MethodPost:
		s.postItemRekey(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// listItemRekey returns every stored item and response body to the moderator.
func (s *Server) listItemRekey(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
	if err != nil {
		http.Error(w, "bad timestamp", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(q.Get("public_key"), q.Get("signature"))
	communitySig, sigErr := base64.StdEncoding.DecodeString(q.Get("community_signature"))
	if !ok || sigErr != nil {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("item-rekey-read"), sig, communitySig, pub)
	if !ok {
		return
	}
	if !s.requireModeratorCurrentKey(w, c, cid, peerID, ts, []byte("item-rekey-read"), communitySig) {
		return
	}
	items, err := s.store.ListAllCommunityItems(cid)
	if err != nil {
		http.Error(w, "community items unavailable", http.StatusInternalServerError)
		return
	}
	responses, err := s.store.ListAllCommunityItemResponses(cid)
	if err != nil {
		http.Error(w, "community items unavailable", http.StatusInternalServerError)
		return
	}
	type itemRow struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
		Body string `json:"body"`
	}
	type responseRow struct {
		Kind         string `json:"kind"`
		ID           string `json:"id"`
		PeerID       string `json:"peer_id"`
		ResponseKind string `json:"response_kind"`
		Body         string `json:"body"`
	}
	itemOut := make([]itemRow, 0, len(items))
	for _, item := range items {
		itemOut = append(itemOut, itemRow{Kind: item.Kind, ID: item.ID, Body: base64.StdEncoding.EncodeToString(item.Body)})
	}
	responseOut := make([]responseRow, 0, len(responses))
	for _, rec := range responses {
		responseOut = append(responseOut, responseRow{
			Kind: rec.ItemKind, ID: rec.ItemID, PeerID: rec.PeerID,
			ResponseKind: rec.ResponseKind, Body: base64.StdEncoding.EncodeToString(rec.Body),
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"items": itemOut, "responses": responseOut})
}

// postItemRekey stores replacement item and response ciphertexts.
func (s *Server) postItemRekey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CommunityID        string `json:"community_id"`
		CommunitySignature string `json:"community_signature"`
		PeerID             string `json:"peer_id"`
		Timestamp          int64  `json:"timestamp"`
		Signature          string `json:"signature"`
		PublicKey          string `json:"public_key"`
		Items              []struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
			Body string `json:"body"`
		} `json:"items"`
		Responses []struct {
			Kind         string `json:"kind"`
			ID           string `json:"id"`
			PeerID       string `json:"peer_id"`
			ResponseKind string `json:"response_kind"`
			Body         string `json:"body"`
		} `json:"responses"`
	}
	if err := decodeCappedJSON(r, maxItemRekeyRequest, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	communitySig, sigErr := base64.StdEncoding.DecodeString(req.CommunitySignature)
	payload := []byte("item-rekey")
	if !ok || sigErr != nil || !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, req.CommunityID, req.PeerID, req.Timestamp, payload, sig, communitySig, pub)
	if !ok {
		return
	}
	if !s.requireModeratorCurrentKey(w, c, req.CommunityID, req.PeerID, req.Timestamp, payload, communitySig) {
		return
	}
	items := make([]storage.CommunityItemRekey, 0, len(req.Items))
	for _, item := range req.Items {
		body, err := base64.StdEncoding.DecodeString(item.Body)
		if err != nil || len(body) == 0 || len(body) > maxCommunityItemBody {
			http.Error(w, "bad item rekey", http.StatusBadRequest)
			return
		}
		items = append(items, storage.CommunityItemRekey{Kind: item.Kind, ID: item.ID, Body: body})
	}
	responses := make([]storage.CommunityItemResponseRekey, 0, len(req.Responses))
	for _, rec := range req.Responses {
		body, err := base64.StdEncoding.DecodeString(rec.Body)
		if err != nil || len(body) == 0 || len(body) > maxCommunityItemBody {
			http.Error(w, "bad item rekey", http.StatusBadRequest)
			return
		}
		responses = append(responses, storage.CommunityItemResponseRekey{
			ItemKind: rec.Kind, ItemID: rec.ID, PeerID: rec.PeerID,
			ResponseKind: rec.ResponseKind, Body: body,
		})
	}
	if err := s.store.ReplaceCommunityItemBodies(req.CommunityID, items); err != nil {
		http.Error(w, "item rekey refused", http.StatusConflict)
		return
	}
	if err := s.store.ReplaceCommunityItemResponseBodies(req.CommunityID, responses); err != nil {
		http.Error(w, "item rekey refused", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// requireModeratorCurrentKey refuses a non-moderator and a proof made only
// with the previous community key. Rekey writes happen after the rotation,
// when the moderator already holds the new secret.
func (s *Server) requireModeratorCurrentKey(w http.ResponseWriter, c *Community, cid, peerID string, ts int64, payload, communitySig []byte) bool {
	c.mu.RLock()
	creator := c.creator
	currentKey := c.communityKey
	c.mu.RUnlock()
	if creator == "" || creator != peerID {
		http.Error(w, "not moderator", http.StatusForbidden)
		return false
	}
	if !verifyEncodedCommunityKey(currentKey, cid, peerID, ts, payload, communitySig) {
		http.Error(w, "invalid community signature", http.StatusUnauthorized)
		return false
	}
	return true
}
