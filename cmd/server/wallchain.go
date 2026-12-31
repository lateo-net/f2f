//go:build linux

package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
	"golang.org/x/time/rate"
)

// wallPageDefault is the GET /v1/wall page when the client omits limit.
// wallPageMax is the largest page this server will return. The wall-read
// burst follows max_wall_records so one full chain download still fits.
const (
	wallPageDefault = 128
	wallPageMax     = 128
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
// GET requires the same peer and community proofs plus current presence.
// noteWallFetch logs the reload, never the ciphertext.
func (s *Server) handleWall(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.postWallRecord(w, r)
		return
	}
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
	if !ok {
		http.Error(w, "bad public key or signature", http.StatusBadRequest)
		return
	}
	communitySig, err := base64.StdEncoding.DecodeString(q.Get("community_signature"))
	if err != nil {
		http.Error(w, "bad community signature", http.StatusBadRequest)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("wall-read"), sig, communitySig, pub)
	if !ok {
		return
	}
	if !s.allowWallRead(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	offset, limit, ok := wallPage(q.Get("offset"), q.Get("limit"))
	if !ok {
		http.Error(w, "bad page", http.StatusBadRequest)
		return
	}
	s.noteWallFetch(cid, clientIP(r))
	// Take a final admission check and both wall snapshots under the same
	// community lock. Wall appends and kicks use that lock too, so a revocation
	// cannot slip between the authorization and the stored-data read.
	c.mu.Lock()
	if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	legacy := s.legacyWallLocked(c, cid)
	var tip string
	var recs []storage.WallRecord
	if s.store != nil && cid != "" {
		var err error
		tip, recs, err = s.store.ListWallRecords(cid)
		if err != nil {
			c.mu.Unlock()
			log.Printf("wall list %s: %v", shortID(cid), err)
			http.Error(w, "wall unavailable", http.StatusInternalServerError)
			return
		}
	}
	c.mu.Unlock()
	if recs == nil {
		recs = []storage.WallRecord{}
	}
	if offset > len(recs) {
		offset = len(recs)
	}
	end := offset + limit
	if end > len(recs) {
		end = len(recs)
	}
	page := recs[offset:end]
	// The legacy blob is the old whole-wall ciphertext. Later pages omit it
	// so a client concatenating pages does not apply that prefix twice.
	if offset > 0 {
		legacy = nil
	}
	out := make([]map[string]any, 0, len(page))
	for _, rec := range page {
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
		"offset":  offset,
		"limit":   limit,
	})
}

// allowWallRead is the per-address budget for GET /v1/wall.
// Two reads per second. The burst follows max_wall_records: one token per
// page of 128, plus eight, so a full chain download fits without a separate setting.
func (s *Server) allowWallRead(ip string) bool {
	return s.allowLimiter(&s.wallReadLimiter, ip, rate.Limit(2), s.wallReadBurst())
}

// wallPage reads offset and limit. An omitted limit uses wallPageDefault.
// A limit above wallPageMax is cut to that cap. A negative or unreadable
// value is refused.
func wallPage(offsetRaw, limitRaw string) (offset, limit int, ok bool) {
	limit = wallPageDefault
	if offsetRaw != "" {
		n, err := strconv.Atoi(offsetRaw)
		if err != nil || n < 0 {
			return 0, 0, false
		}
		offset = n
	}
	if limitRaw != "" {
		n, err := strconv.Atoi(limitRaw)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		if n > wallPageMax {
			n = wallPageMax
		}
		limit = n
	}
	return offset, limit, true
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

// wallRevision is the current wall hint for presence. When SQLite is available,
// it is derived from the persisted records so another process's append or hide
// is visible immediately; the in-memory counter is only a fallback.
func (s *Server) wallRevision(c *Community, cid string) uint64 {
	if c == nil {
		return 0
	}
	if s.store != nil && cid != "" {
		if rev, err := s.store.WallRevision(cid); err == nil {
			return rev
		}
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

// legacyWallLocked returns the old single ciphertext, if one was stored before
// the chain. The caller holds c.mu for writing, which also permits filling the
// in-memory cache. A read error yields nil so new records can still be served.
func (s *Server) legacyWallLocked(c *Community, cid string) []byte {
	if cid == "" {
		return nil
	}
	if c != nil && len(c.wall) > 0 {
		return c.wall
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
	if c != nil && len(c.wall) == 0 {
		c.wall = stored
	}
	return stored
}

// postWallRecord verifies one signed append or drop and writes it outside the community lock.
func (s *Server) postWallRecord(w http.ResponseWriter, r *http.Request) {
	if !s.allowWrite(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	body, tooBig, err := readBody(r.Body, s.wallRequestLimit())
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
	log.Printf("wall change received kind=%s community=%s peer=%s", req.Kind, shortID(req.CommunityID), shortID(req.PeerID))
	if req.Kind == "drop" {
		if s.dropWallRecord(w, c, req.CommunityID, req.PeerID, req.Hash) {
			s.clearFailures(clientIP(r), req.CommunityID)
		}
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
	if len(raw) > s.wallRecordLimit() {
		http.Error(w, "wall too large", http.StatusRequestEntityTooLarge)
		return
	}
	// Admission and the append must be one critical section. Otherwise a
	// concurrent ban, kick, or leave can revoke the peer between the initial
	// check and the database write. The revision is advanced in the same section
	// so clients cannot observe a new wall without the corresponding revision.
	c.mu.Lock()
	if reason, status := s.admissionErrorLocked(c, req.PeerID, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	if req.Kind == "msg" {
		if peerSilencedLocked(c, req.PeerID, time.Now().Unix()) {
			c.mu.Unlock()
			http.Error(w, "peer is silenced", http.StatusForbidden)
			return
		}
		blocked, policyErr := s.wallMsgBlockedLocked(c, req.CommunityID, req.PeerID)
		if policyErr != nil {
			c.mu.Unlock()
			http.Error(w, "wall unavailable", http.StatusInternalServerError)
			return
		}
		if blocked {
			c.mu.Unlock()
			http.Error(w, "wall locked", http.StatusForbidden)
			return
		}
		banned, policyErr := s.store.IsWallPosterBanned(req.CommunityID, req.PeerID)
		if policyErr != nil {
			c.mu.Unlock()
			http.Error(w, "wall unavailable", http.StatusInternalServerError)
			return
		}
		if banned {
			c.mu.Unlock()
			http.Error(w, "wall posting revoked", http.StatusForbidden)
			return
		}
	}
	// An ignore dismisses reports. Only the current creator may append one,
	// so a member cannot grow the chain with records honest clients would skip.
	if req.Kind == "ignore" && s.creatorLocked(c, req.CommunityID) != req.PeerID {
		c.mu.Unlock()
		http.Error(w, "not moderator", http.StatusForbidden)
		return
	}
	hash, tip, state, err := s.store.AppendWallRecord(req.CommunityID, req.PeerID, req.Prev, req.Kind, raw, s.wallCountLimit(), s.wallChainLimit())
	if err != nil {
		c.mu.Unlock()
		log.Printf("wall append %s: %v", shortID(req.CommunityID), err)
		http.Error(w, "wall not stored", http.StatusInternalServerError)
		return
	}
	if state == "ok" {
		c.wallRev++
	}
	c.mu.Unlock()
	switch state {
	case "conflict":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		// The tip is a hash, not ciphertext. The client needs it to retry.
		_, _ = io.WriteString(w, "conflict\n"+tip)
	case "full":
		http.Error(w, "wall full", http.StatusRequestEntityTooLarge)
	default:
		s.clearFailures(clientIP(r), req.CommunityID)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"hash": hash, "tip": tip})
	}
}

// creatorLocked returns the persisted current moderator while the caller holds
// c.mu. Reading the row here prevents a stale in-memory role from authorizing a
// transfer or moderation action after another process changed it. If storage is
// unavailable, the role is empty and the operation fails closed.
func (s *Server) creatorLocked(c *Community, cid string) string {
	if s.store != nil {
		creator, err := s.store.GetCreator(cid)
		if err != nil {
			return ""
		}
		return creator
	}
	if c == nil {
		return ""
	}
	return c.creator
}

// wallMsgBlockedLocked reports whether this community reserved messages for
// the moderator. Reactions, reports, deletions, and ignores stay allowed for a
// locked wall: the server cannot see which message they point at. An ignore is
// still refused unless the signer is the moderator. The caller holds c.mu, so
// the role used here cannot change during the subsequent wall mutation.
func (s *Server) wallMsgBlockedLocked(c *Community, cid, peerID string) (bool, error) {
	if s.store == nil {
		return false, errors.New("wall store unavailable")
	}
	mode, err := s.store.GetSettingE(wallPostSetting(cid), "all")
	if err != nil {
		return false, err
	}
	if mode != "mod" {
		return false, nil
	}
	return peerID != s.creatorLocked(c, cid), nil
}

// dropWallRecord hides one record when the signer wrote it or is the moderator.
// A second drop of the same hash succeeds and leaves the tip where it is.
// The community lock makes the admission, ownership, hide, and revision checks
// atomic with kicks, bans, leaves, and other wall writes. The caller has already
// performed the signature and rate-limit checks.
func (s *Server) dropWallRecord(w http.ResponseWriter, c *Community, cid, peerID, hash string) bool {
	if !hexHash(hash) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
		http.Error(w, reason, status)
		return false
	}
	owner, hidden, found, err := s.store.LookupWallRecord(cid, hash)
	if err != nil {
		log.Printf("wall drop %s: %v", shortID(cid), err)
		http.Error(w, "wall unavailable", http.StatusInternalServerError)
		return false
	}
	if !found {
		http.Error(w, "not found", http.StatusNotFound)
		return false
	}
	creator := s.creatorLocked(c, cid)
	if owner != peerID && creator != peerID {
		http.Error(w, "not allowed", http.StatusForbidden)
		return false
	}
	if !hidden {
		if err := s.store.HideWallRecord(cid, hash); err != nil {
			log.Printf("wall drop %s: %v", shortID(cid), err)
			http.Error(w, "wall not stored", http.StatusInternalServerError)
			return false
		}
		c.wallRev++
	}
	tip, err := s.store.WallTip(cid)
	if err != nil {
		log.Printf("wall drop %s: %v", shortID(cid), err)
		http.Error(w, "wall unavailable", http.StatusInternalServerError)
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"hash": hash, "tip": tip})
	return true
}

// wallFetch remembers recent GET /v1/wall times for one address and community.
type wallFetch struct {
	at       []time.Time
	logged   time.Time
	spamAt   time.Time
	last     time.Time // last request, used to expire a saturated history safely
	count    int       // requests in this episode, including timestamps not retained
	overflow bool      // the rolling history exceeded the reload log threshold
}

// pruneWallFetches removes entries with no request or log activity in the
// current minute. The caller must hold s.mu for writing. In particular, a
// recent request, log, or spam timestamp keeps an entry even if its request
// slice is empty; the last-used timestamp is what protects saturated episodes.
func pruneWallFetches(entries map[string]*wallFetch, cut time.Time) {
	for key, f := range entries {
		if f == nil {
			delete(entries, key)
			continue
		}
		recent := f.logged.After(cut) || f.spamAt.After(cut) || f.last.After(cut)
		for _, at := range f.at {
			if at.After(cut) {
				recent = true
				break
			}
		}
		if !recent {
			delete(entries, key)
		}
	}
}

// noteWallFetch counts a wall reload.
// One line per minute records that this address read this community, with the count.
// Past the reload threshold the line says spam, still at most once a minute.
// The threshold follows max_wall_records, so a normal chain download is not spam.
// The ciphertext is never included. A full live map refuses a new key rather
// than discarding another address's counters.
func (s *Server) noteWallFetch(cid, ip string) {
	const window = time.Minute
	limit := s.wallFetchLimit()
	now := time.Now()
	key := ip + "|" + cid
	cut := now.Add(-window)
	s.mu.Lock()
	f, exists := s.wallFetches[key]
	if !exists {
		if s.wallFetches == nil {
			s.wallFetches = map[string]*wallFetch{}
		}
		pruneWallFetches(s.wallFetches, cut)
		if len(s.wallFetches) >= maxWallFetchEntries {
			s.mu.Unlock()
			return
		}
		f = &wallFetch{}
		s.wallFetches[key] = f
	} else if f == nil {
		f = &wallFetch{}
		s.wallFetches[key] = f
	}

	// A saturated history is reset only after a full minute without a request.
	// The last-used timestamp makes that reset explicit and prevents a live
	// spam episode from being cleared merely to make room for another key.
	if f.overflow && !f.last.IsZero() && now.Sub(f.last) >= window {
		f.at = nil
		f.count = 0
		f.overflow = false
		f.logged = time.Time{}
		f.spamAt = time.Time{}
	}
	if f.overflow && f.count <= limit {
		f.overflow = false
	}
	f.last = now

	n := 0
	spam := false
	routine := false
	if f.overflow {
		// The retained slice is saturated. Count the request without retaining
		// another timestamp; spamAt and logged provide the existing cooldown.
		f.count++
		n = f.count
		spam = f.spamAt.IsZero() || now.Sub(f.spamAt) >= window
	} else {
		kept := f.at[:0]
		for _, t := range f.at {
			if t.After(cut) {
				kept = append(kept, t)
			}
		}
		if len(kept) >= limit+1 {
			// Keep at most limit+1 timestamps. Further requests use
			// count and last instead of growing this per-key slice forever.
			f.at = kept
			f.overflow = true
			f.count = len(kept) + 1
			n = f.count
			spam = f.spamAt.IsZero() || now.Sub(f.spamAt) >= window
		} else {
			f.at = append(kept, now)
			f.count = len(f.at)
			n = f.count
			if n > limit {
				f.overflow = true
			}
			spam = n > limit && (f.spamAt.IsZero() || now.Sub(f.spamAt) >= window)
			routine = !spam && (f.logged.IsZero() || now.Sub(f.logged) >= window)
		}
	}
	if spam {
		f.spamAt = now
		f.logged = now
	} else if routine {
		f.logged = now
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
