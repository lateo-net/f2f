package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
)

// wallKinds are the only append kinds. drop is a separate signed action.
func wallKindOK(kind string) bool {
	switch kind {
	case "msg", "react", "report", "delete", "ignore":
		return true
	default:
		return false
	}
}

// hexHash accepts the lowercase SHA-256 hex this server itself produces.
func hexHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f':
		default:
			return false
		}
	}
	return true
}

// handleWall appends one opaque record, hides one, or lists the chain.
// A POST that still carries a whole-wall blob is refused: one member must
// not be able to replace everyone else's history.
// GET stays unsigned. noteWallFetch logs the reload, never the ciphertext.
func (s *Server) handleWall(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.postWallRecord(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cid := r.URL.Query().Get("community_id")
	s.noteWallFetch(cid, clientIP(r))
	legacy := s.legacyWall(cid)
	var tip string
	var recs []storage.WallRecord
	if s.store != nil && cid != "" {
		var err error
		tip, recs, err = s.store.ListWallRecords(cid)
		if err != nil {
			log.Printf("wall list %s: %v", shortID(cid), err)
			http.Error(w, "wall unavailable", http.StatusInternalServerError)
			return
		}
	}
	if recs == nil {
		recs = []storage.WallRecord{}
	}
	out := make([]map[string]any, 0, len(recs))
	for _, rec := range recs {
		// at is the server receipt time. The ciphertext is not opened to find it.
		row := map[string]any{
			"hash":    rec.Hash,
			"peer_id": rec.PeerID,
			"prev":    rec.Prev,
			"kind":    rec.Kind,
			"body":    base64.StdEncoding.EncodeToString(rec.Body),
		}
		if rec.At > 0 {
			row["at"] = rec.At
		}
		out = append(out, row)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"tip":     tip,
		"legacy":  base64.StdEncoding.EncodeToString(legacy),
		"records": out,
	})
}

// bumpWallRev advances the presence hint after a visible wall change.
// A restart starts again at zero. Clients treat that as a new revision and
// download once. The counter carries no ciphertext.
func (s *Server) bumpWallRev(cid string) {
	s.mu.RLock()
	c := s.communities[cid]
	s.mu.RUnlock()
	if c == nil {
		return
	}
	c.mu.Lock()
	c.wallRev++
	c.mu.Unlock()
}

// wallRevision is the current wall hint for presence.
// A nil community is zero, which is also the revision before any post.
func (s *Server) wallRevision(c *Community) uint64 {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.wallRev
}

// peerHasSignal reports whether this peer has a signal waiting.
// The payload stays in the signal queue. Presence only carries the flag.
func (s *Server) peerHasSignal(c *Community, peer string) bool {
	if c == nil || peer == "" {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.signals[peer]) > 0
}

// legacyWall is the old single ciphertext, if one was stored before the chain.
// A read error yields nil so the new records can still be served.
func (s *Server) legacyWall(cid string) []byte {
	if cid == "" {
		return nil
	}
	// A wall read must not create an in-memory community. Presence is the only join path.
	c := s.existingCommunity(cid)
	if c != nil {
		c.mu.RLock()
		blob := c.wall
		c.mu.RUnlock()
		if len(blob) > 0 {
			return blob
		}
	}
	if s.store == nil {
		return nil
	}
	stored, err := s.store.LoadWall(cid)
	if err != nil {
		log.Printf("wall legacy %s: %v", shortID(cid), err)
		return nil
	}
	if len(stored) == 0 {
		return nil
	}
	if c != nil {
		c.mu.Lock()
		if len(c.wall) == 0 {
			c.wall = stored
		}
		stored = c.wall
		c.mu.Unlock()
	}
	return stored
}

// postWallRecord verifies one signed append or drop and writes it outside the community lock.
func (s *Server) postWallRecord(w http.ResponseWriter, r *http.Request) {
	if !s.allowWrite(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	body, tooBig, err := readBody(r.Body, maxWallRequest)
	if err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if tooBig {
		http.Error(w, "wall too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		Kind        string `json:"kind"`
		Prev        string `json:"prev"`
		Body        string `json:"body"`
		Hash        string `json:"hash"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if json.Unmarshal(body, &req) != nil || req.CommunityID == "" || req.PeerID == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	// The historical whole-blob write has no kind. Refuse it before any store.
	if req.Kind == "" {
		http.Error(w, "wall append required", http.StatusBadRequest)
		return
	}
	if len(req.CommunityID) < 8 || len(req.CommunityID) > 128 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	pubBytes, err := base64.StdEncoding.DecodeString(req.PublicKey)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	sig, err := base64.StdEncoding.DecodeString(req.Signature)
	if err != nil {
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}
	pub := ed25519.PublicKey(pubBytes)
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	var payload []byte
	if req.Kind == "drop" {
		payload = protocol.WallDropPayload(req.Hash)
	} else if wallKindOK(req.Kind) {
		payload = protocol.WallAppendPayload(req.Prev, req.Kind, req.Body)
	} else {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)
	c := s.existingCommunity(req.CommunityID)
	if !s.admit(w, c, req.PeerID) {
		return
	}
	if !s.allowPeerWall(req.PeerID) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	if s.store == nil {
		http.Error(w, "wall unavailable", http.StatusInternalServerError)
		return
	}
	if req.Kind == "drop" {
		s.dropWallRecord(w, req.CommunityID, req.PeerID, req.Hash)
		return
	}
	if req.Prev != "" && !hexHash(req.Prev) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	raw, err := base64.StdEncoding.DecodeString(req.Body)
	if err != nil || len(raw) == 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(raw) > maxWallRecord {
		http.Error(w, "wall too large", http.StatusRequestEntityTooLarge)
		return
	}
	if req.Kind == "msg" && s.wallMsgBlocked(req.CommunityID, req.PeerID) {
		http.Error(w, "wall locked", http.StatusForbidden)
		return
	}
	if req.Kind == "msg" {
		banned, err := s.store.IsWallPosterBanned(req.CommunityID, req.PeerID)
		if err != nil {
			http.Error(w, "wall unavailable", http.StatusInternalServerError)
			return
		}
		if banned {
			http.Error(w, "wall posting revoked", http.StatusForbidden)
			return
		}
	}
	// An ignore dismisses reports. Only the community creator may append one,
	// so a member cannot grow the chain with records honest clients would skip.
	if req.Kind == "ignore" && !s.isCreator(req.CommunityID, req.PeerID) {
		http.Error(w, "not moderator", http.StatusForbidden)
		return
	}
	hash, tip, state, err := s.store.AppendWallRecord(req.CommunityID, req.PeerID, req.Prev, req.Kind, raw, maxWallCount, maxWallChain)
	if err != nil {
		log.Printf("wall append %s: %v", shortID(req.CommunityID), err)
		http.Error(w, "wall not stored", http.StatusInternalServerError)
		return
	}
	switch state {
	case "conflict":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		// The tip is a hash, not ciphertext. The client needs it to retry.
		_, _ = io.WriteString(w, "conflict\n"+tip)
	case "full":
		http.Error(w, "wall full", http.StatusRequestEntityTooLarge)
	default:
		s.bumpWallRev(req.CommunityID)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"hash": hash, "tip": tip})
	}
}

// wallMsgBlocked is true when this community reserved messages for the moderator.
// Reactions, reports, deletions, and ignores stay allowed for a locked wall:
// the server cannot see which message they point at. An ignore is still
// refused unless the signer is the moderator.
func (s *Server) wallMsgBlocked(cid, peerID string) bool {
	if s.store == nil {
		return false
	}
	if s.store.GetSetting(wallPostSetting(cid), "all") != "mod" {
		return false
	}
	return peerID != s.creatorPeer(cid)
}

// dropWallRecord hides one record when the signer wrote it or is the moderator.
// A second drop of the same hash succeeds and leaves the tip where it is.
func (s *Server) dropWallRecord(w http.ResponseWriter, cid, peerID, hash string) {
	if !hexHash(hash) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	owner, hidden, found, err := s.store.LookupWallRecord(cid, hash)
	if err != nil {
		log.Printf("wall drop %s: %v", shortID(cid), err)
		http.Error(w, "wall unavailable", http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if owner != peerID && s.creatorPeer(cid) != peerID {
		http.Error(w, "not allowed", http.StatusForbidden)
		return
	}
	if !hidden {
		if err := s.store.HideWallRecord(cid, hash); err != nil {
			log.Printf("wall drop %s: %v", shortID(cid), err)
			http.Error(w, "wall not stored", http.StatusInternalServerError)
			return
		}
		s.bumpWallRev(cid)
	}
	tip, err := s.store.WallTip(cid)
	if err != nil {
		log.Printf("wall drop %s: %v", shortID(cid), err)
		http.Error(w, "wall unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"hash": hash, "tip": tip})
}

// wallFetch remembers recent GET /v1/wall times for one address and community.
type wallFetch struct {
	at     []time.Time
	logged time.Time
	spamAt time.Time
}

// wallFetchLimit is how many reloads of one community from one address
// fit in a minute before the server calls it spam. A client asks about
// twice a minute, so this still leaves room for a few older-page clicks.
const wallFetchLimit = 12

// noteWallFetch counts a wall reload.
// One line per minute records that this address read this community, with the count.
// Past wallFetchLimit the line says spam, still at most once a minute.
// The ciphertext is never included.
func (s *Server) noteWallFetch(cid, ip string) {
	const window = time.Minute
	now := time.Now()
	key := ip + "|" + cid
	s.mu.Lock()
	if s.wallFetches == nil {
		s.wallFetches = map[string]*wallFetch{}
	}
	f := s.wallFetches[key]
	if f == nil {
		f = &wallFetch{}
		s.wallFetches[key] = f
	}
	cut := now.Add(-window)
	kept := f.at[:0]
	for _, t := range f.at {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	f.at = append(kept, now)
	n := len(f.at)
	spam := n > wallFetchLimit && (f.spamAt.IsZero() || now.Sub(f.spamAt) >= window)
	routine := !spam && (f.logged.IsZero() || now.Sub(f.logged) >= window)
	if spam {
		f.spamAt = now
		f.logged = now
	} else if routine {
		f.logged = now
	}
	if len(s.wallFetches) > 2048 {
		for k, e := range s.wallFetches {
			if len(e.at) == 0 || !e.at[len(e.at)-1].After(cut) {
				delete(s.wallFetches, k)
			}
		}
	}
	s.mu.Unlock()
	if spam {
		log.Printf("wall reload spam %s from %s: %d requests in 1 min", shortID(cid), ip, n)
		return
	}
	if routine {
		word := "requests"
		if n == 1 {
			word = "request"
		}
		log.Printf("wall reload %s from %s: %d %s in 1 min", shortID(cid), ip, n, word)
	}
}
