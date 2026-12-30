//go:build linux

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"time"

	"golang.org/x/time/rate"
)

// defaultIndexTTLHours is how long this server keeps one client's encrypted
// index when the configuration does not say otherwise. The clock starts at
// the last accepted upload. Nothing stored on the clients is removed.
const defaultIndexTTLHours = 128

// maxIndexBlob is the largest encrypted file index one member may store.
// The RAM budget still applies on top of this per-blob cap.
const maxIndexBlob = 32 << 20

// cleanupIndexes expires indexes held by this server, in memory or in its SQLite store.
func (s *Server) cleanupIndexes(ttlHours int) {
	if ttlHours <= 0 {
		ttlHours = defaultIndexTTLHours
	}
	cutoff := time.Now().Add(-time.Duration(ttlHours) * time.Hour).Unix()
	s.mu.Lock()
	for _, c := range s.communities {
		c.mu.Lock()
		for id, ts := range c.indexTS {
			if ts < cutoff {
				s.indexBytes -= int64(len(c.indexes[id]))
				delete(c.indexes, id)
				delete(c.indexTS, id)
			}
		}
		c.mu.Unlock()
	}
	if s.indexBytes < 0 {
		s.indexBytes = 0
	}
	s.mu.Unlock()
	if s.persistIndexes && s.store != nil {
		if n, err := s.store.PurgeFileIndexesBefore(cutoff); err != nil {
			log.Printf("expired file indexes: %v", err)
		} else if n > 0 {
			log.Printf("expired %d server-stored file indexes", n)
		}
	}
}

// allowIndex enforces a per-address budget on GET /v1/index only.
// Two requests per second, with a burst of eight, covers a search that
// downloads one community index and still refuses a fetch flood.
// Uploads use allowIndexPost. The search text itself never reaches the server.
func (s *Server) allowIndex(ip string) bool {
	return s.allowLimiter(&s.ipLimiter, ip, 2, 8)
}

// allowIndexPost limits how often one address may upload an index.
// The check happens before the body is read, so a loop cannot keep sending
// a large blob. A small burst leaves headroom for legacy clients and independent senders.
func (s *Server) allowIndexPost(ip string) bool {
	return s.allowLimiter(&s.indexPostLimiter, ip, rate.Every(indexPostInterval), indexPostBurst)
}

// allowIndexReplace limits how often one member may replace the bytes of
// their index in one community. The key is the member and the community,
// so several addresses cannot take turns rewriting the same slot.
func (s *Server) allowIndexReplace(peer, cid string) bool {
	if peer == "" || cid == "" {
		return false
	}
	return s.allowLimiter(&s.indexReplaceLimiter, peer+"|"+cid, rate.Every(indexReplaceInterval), indexReplaceBurst)
}

// allowLimiter returns a token from the named bucket, creating it on first use.
// The map pointer is the server field, so a test with a zero Server still works.
// A full map refuses only new keys; existing keys keep their original limiter.
func (s *Server) allowLimiter(bucket *map[string]*rate.Limiter, key string, limit rate.Limit, burst int) bool {
	s.mu.Lock()
	lim, ok := boundedLimiter(bucket, key, limit, burst)
	s.mu.Unlock()
	if !ok {
		return false
	}
	return lim.Allow()
}

// defaultMaxClients is the per-community membership cap when the config omits it.
// The server keeps at most one file index per allowed client.
const defaultMaxClients = 32

// indexBudget is how many encrypted index bytes the process may hold.
// avail is RAM the OS can still hand out; held is what indexes already occupy.
// Half of the sum tracks a machine whose free memory moves, without a fixed file size.
func indexBudget(avail, held int64) int64 {
	if avail < 0 {
		avail = 0
	}
	if held < 0 {
		held = 0
	}
	return (avail + held) / 2
}

// indexWarnPercent is the share of the index budget at which the server
// warns that memory is running out. At 100% new indexes are refused.
const indexWarnPercent = 80

// indexLevel names how full the index budget is: ok, high, or full.
// pct is used bytes over the budget, which can pass 100 when RAM has shrunk.
func indexLevel(used, budget int64) (level string, pct int) {
	if budget <= 0 {
		if used > 0 {
			return "full", 100
		}
		return "ok", 0
	}
	pct = int(used * 100 / budget)
	switch {
	case used >= budget:
		return "full", pct
	case pct >= indexWarnPercent:
		return "high", pct
	default:
		return "ok", pct
	}
}

// indexUse reads the current index budget without logging.
func (s *Server) indexUse() (level string, pct int, used, budget int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	used = s.indexBytes
	budget = indexBudget(readAvailableRAM(), used)
	level, pct = indexLevel(used, budget)
	return level, pct, used, budget
}

// reportIndexPressure writes the index budget to the log when it is getting
// full, when a write is refused, and when it recovers. A quiet high level is
// repeated at most every ten minutes so the line is not lost in a long run.
func (s *Server) reportIndexPressure(refused bool) {
	level, pct, used, budget := s.indexUse()
	s.mu.Lock()
	prev := s.indexLevel
	if prev == "" {
		prev = "ok"
	}
	last := s.indexLevelLog
	changed := prev != level
	due := level != "ok" && time.Since(last) >= 10*time.Minute
	if changed || due || refused {
		s.indexLevel = level
		s.indexLevelLog = time.Now()
	}
	s.mu.Unlock()
	if !changed && !due && !refused {
		return
	}
	switch {
	case refused:
		log.Printf("file index refused: indexes use %d%% of the RAM budget (%d/%d bytes)", pct, used, budget)
	case level == "full":
		log.Printf("file indexes full: %d%% of the RAM budget (%d/%d bytes)", pct, used, budget)
	case level == "high":
		log.Printf("file indexes approaching the RAM budget: %d%% (%d/%d bytes)", pct, used, budget)
	case changed:
		log.Printf("file indexes back under the RAM budget: %d%% (%d/%d bytes)", pct, used, budget)
	}
}

// clientLimit is the number of clients allowed in one community.
func (s *Server) clientLimit() int {
	if s.maxClients <= 0 {
		return defaultMaxClients
	}
	return s.maxClients
}

// sameIndex reports whether blob is already the stored index for this member.
// A read error is reported as not the same, so the caller tries a normal write.
func (s *Server) sameIndex(c *Community, cid, peer string, blob []byte) bool {
	if s.persistIndexes && s.store != nil {
		prev, err := s.store.FileIndex(cid, peer)
		return err == nil && bytes.Equal(prev, blob)
	}
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	prev, ok := c.indexes[peer]
	return ok && bytes.Equal(prev, blob)
}

// touchIndex moves the receipt time forward without copying the blob.
// The server TTL is based on that time. An identical upload keeps the copy
// alive without spending the replacement budget.
func (s *Server) touchIndex(c *Community, cid, peer string) {
	if s.persistIndexes && s.store != nil {
		if err := s.store.TouchFileIndex(cid, peer); err != nil {
			log.Printf("index touch: %v", err)
		}
		return
	}
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.indexes[peer]; !ok {
		return
	}
	if c.indexTS == nil {
		c.indexTS = make(map[string]int64)
	}
	c.indexTS[peer] = time.Now().Unix()
}

// putIndex stores one encrypted file index.
// It refuses an empty blob, a new peer when the community already holds one
// index per allowed client, and a write that would pass half of the RAM
// still available. Replacing a client's own index is allowed when it fits.
func (s *Server) putIndex(c *Community, cid, peer string, blob []byte) int {
	if peer == "" || len(peer) > 128 || len(blob) == 0 || len(blob) > maxIndexBlob {
		return http.StatusRequestEntityTooLarge
	}
	if s.persistIndexes && s.store != nil {
		code := s.putIndexOnDisk(cid, peer, blob)
		if code == http.StatusTooManyRequests {
			s.reportIndexPressure(true)
		}
		return code
	}
	// s.mu before c.mu, same order as cleanupIndexes.
	s.mu.Lock()
	c.mu.Lock()
	code, pressure := s.putIndexMemoryLocked(c, peer, blob)
	c.mu.Unlock()
	s.mu.Unlock()
	if pressure {
		s.reportIndexPressure(true)
	} else if code == 0 {
		s.reportIndexPressure(false)
	}
	return code
}

// putIndexMemoryLocked stores an in-memory index while both server and
// community locks are held. The boolean reports a RAM-pressure refusal.
func (s *Server) putIndexMemoryLocked(c *Community, peer string, blob []byte) (code int, pressure bool) {
	if _, exists := c.indexes[peer]; !exists && len(c.indexes) >= s.clientLimit() {
		return http.StatusTooManyRequests, false
	}
	prev := c.indexes[peer]
	delta := int64(len(blob) - len(prev))
	if s.indexBytes+delta > indexBudget(readAvailableRAM(), s.indexBytes) {
		return http.StatusTooManyRequests, true
	}
	stored := append([]byte(nil), blob...)
	c.indexes[peer] = stored
	if c.indexTS == nil {
		c.indexTS = make(map[string]int64)
	}
	c.indexTS[peer] = time.Now().Unix()
	s.indexBytes += delta
	return 0, false
}

// putIndexAdmitted stores an upload only if the peer is still admitted while
// the write is serialized with bans, leaves, and other index uploads.
func (s *Server) putIndexAdmitted(c *Community, cid, peer string, blob []byte) int {
	if c == nil {
		return http.StatusForbidden
	}
	if peer == "" || len(peer) > 128 || len(blob) == 0 || len(blob) > maxIndexBlob {
		return http.StatusRequestEntityTooLarge
	}
	s.mu.Lock()
	c.mu.Lock()
	if _, status := s.admissionErrorLocked(c, peer, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		s.mu.Unlock()
		return status
	}
	var code int
	pressure := false
	if s.persistIndexes && s.store != nil {
		code = s.putIndexOnDisk(cid, peer, blob)
	} else {
		code, pressure = s.putIndexMemoryLocked(c, peer, blob)
	}
	c.mu.Unlock()
	s.mu.Unlock()
	if pressure || code == http.StatusTooManyRequests {
		s.reportIndexPressure(true)
	} else if code == 0 {
		s.reportIndexPressure(false)
	}
	return code
}

// refreshIndexIfSame verifies admission and refreshes an identical stored
// index in one critical section. It returns false when a normal replacement is
// needed, so a concurrent ban cannot turn a retry into a touch after revocation.
func (s *Server) refreshIndexIfSame(c *Community, cid, peer string, blob []byte) (bool, int) {
	if c == nil {
		return false, http.StatusForbidden
	}
	s.mu.Lock()
	c.mu.Lock()
	if _, status := s.admissionErrorLocked(c, peer, time.Now().Unix()); status != 0 {
		c.mu.Unlock()
		s.mu.Unlock()
		return false, status
	}
	if s.persistIndexes && s.store != nil {
		prev, err := s.store.FileIndex(cid, peer)
		if err != nil {
			c.mu.Unlock()
			s.mu.Unlock()
			return false, http.StatusInternalServerError
		}
		if !bytes.Equal(prev, blob) {
			c.mu.Unlock()
			s.mu.Unlock()
			return false, 0
		}
		if err := s.store.TouchFileIndex(cid, peer); err != nil {
			c.mu.Unlock()
			s.mu.Unlock()
			return false, http.StatusInternalServerError
		}
		c.mu.Unlock()
		s.mu.Unlock()
		return true, 0
	}
	prev, ok := c.indexes[peer]
	if !ok || !bytes.Equal(prev, blob) {
		c.mu.Unlock()
		s.mu.Unlock()
		return false, 0
	}
	if c.indexTS == nil {
		c.indexTS = make(map[string]int64)
	}
	c.indexTS[peer] = time.Now().Unix()
	c.mu.Unlock()
	s.mu.Unlock()
	return true, 0
}

// putIndexOnDisk stores one encrypted index in SQLite and drops the bytes.
// The steady-state process no longer holds the blob, which is what frees RAM.
// The client cap and the write share one transaction, so two first uploads
// cannot both pass the cap.
func (s *Server) putIndexOnDisk(cid, peer string, blob []byte) int {
	if len(blob) > maxIndexBlob || int64(len(blob)) > indexBudget(readAvailableRAM(), 0) {
		return http.StatusTooManyRequests
	}
	ok, err := s.store.PutFileIndex(cid, peer, blob, s.clientLimit())
	if err != nil {
		log.Printf("index save: %v", err)
		return http.StatusInternalServerError
	}
	if !ok {
		return http.StatusTooManyRequests
	}
	return 0
}

// handleIndex stores or returns the encrypted file indexes of one community.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	// POST stores an encrypted file index, GET returns the community's blobs.
	// Search queries are not sent here; this only bounds the stored accelerator.
	// Uploads have their own budget so a fetch flood and an upload flood do not share it.
	if r.Method == http.MethodPost {
		if !s.allowIndexPost(clientIP(r)) {
			debugHTTPf("POST /v1/index refused reason=source_ip_rate_limit")
			http.Error(w, "rate limit", http.StatusTooManyRequests)
			return
		}
		s.mu.Lock()
		budget := indexBudget(readAvailableRAM(), s.indexBytes)
		s.mu.Unlock()
		if budget < 1 {
			s.reportIndexPressure(true)
			http.Error(w, "index refused", http.StatusTooManyRequests)
			return
		}
		// Base64 makes the JSON larger than the blob. The decoded blob is checked again.
		limit := int64(maxIndexBlob + maxIndexBlob/3 + 65536)
		if budgetLimit := budget + budget/3 + 65536; budgetLimit < limit {
			limit = budgetLimit
		}
		body, tooBig, err := readBody(r.Body, limit)
		if err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if tooBig {
			http.Error(w, "index too large", http.StatusRequestEntityTooLarge)
			return
		}
		var req struct {
			CommunityID string `json:"community_id"`
			PeerID      string `json:"peer_id"`
			Blob        string `json:"blob"` // base64
			Timestamp   int64  `json:"timestamp"`
			Signature   string `json:"signature"`
			PublicKey   string `json:"public_key"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		// verify signature over the blob
		pubBytes, _ := base64.StdEncoding.DecodeString(req.PublicKey)
		pub := ed25519.PublicKey(pubBytes)
		sig, _ := base64.StdEncoding.DecodeString(req.Signature)
		if !s.checkAuthAllowed(w, r, req.CommunityID) {
			return
		}
		if !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Blob), sig) {
			s.rejectSig(w, r, req.CommunityID)
			return
		}
		blob, err := base64.StdEncoding.DecodeString(req.Blob)
		if err != nil || len(blob) == 0 || len(blob) > maxIndexBlob {
			http.Error(w, "index too large", http.StatusRequestEntityTooLarge)
			return
		}
		c := s.existingCommunity(req.CommunityID)
		if !s.admit(w, c, req.PeerID) {
			return
		}
		// The same bytes only move the receipt time. The check and touch are
		// serialized with admission changes, so a revoked peer cannot refresh a
		// copy between the initial check and this critical section.
		same, refreshStatus := s.refreshIndexIfSame(c, req.CommunityID, req.PeerID, blob)
		if refreshStatus != 0 {
			http.Error(w, "index refused", refreshStatus)
			return
		}
		if same {
			s.clearFailures(clientIP(r), req.CommunityID)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !s.allowIndexReplace(req.PeerID, req.CommunityID) {
			debugHTTPf("POST /v1/index refused reason=peer_community_replace_rate_limit peer=%s community=%s", shortID(req.PeerID), shortID(req.CommunityID))
			http.Error(w, "rate limit", http.StatusTooManyRequests)
			return
		}
		if code := s.putIndexAdmitted(c, req.CommunityID, req.PeerID, blob); code != 0 {
			debugHTTPf("POST /v1/index refused reason=storage_or_capacity status=%d peer=%s community=%s", code, shortID(req.PeerID), shortID(req.CommunityID))
			http.Error(w, "index refused", code)
			return
		}
		s.clearFailures(clientIP(r), req.CommunityID)
		log.Printf("index received from %s in %s (%d bytes)", shortID(req.PeerID), shortID(req.CommunityID), len(blob))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !s.allowIndex(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	// GET — the encrypted index list is a sensitive read. Require the peer
	// signature, the derived-community proof, and current admission.
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
	if err != nil {
		http.Error(w, "bad timestamp", http.StatusBadRequest)
		return
	}
	pubBytes, err := base64.StdEncoding.DecodeString(q.Get("public_key"))
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	sig, err := base64.StdEncoding.DecodeString(q.Get("signature"))
	if err != nil {
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}
	communitySig, err := base64.StdEncoding.DecodeString(q.Get("community_signature"))
	if err != nil {
		http.Error(w, "bad community signature", http.StatusBadRequest)
		return
	}
	pub := ed25519.PublicKey(pubBytes)
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("GET /v1/index"), sig, communitySig, pub)
	if !ok {
		return
	}
	blobs := map[string][]byte{}
	c.mu.RLock()
	if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
		c.mu.RUnlock()
		http.Error(w, reason, status)
		return
	}
	if s.persistIndexes && s.store != nil {
		loaded, err := s.store.LoadFileIndexes(cid)
		if err != nil {
			c.mu.RUnlock()
			http.Error(w, "index unavailable", http.StatusInternalServerError)
			return
		}
		blobs = loaded
	} else {
		for id, blob := range c.indexes {
			blobs[id] = blob
		}
	}
	c.mu.RUnlock()
	out := make(map[string]string, len(blobs))
	for id, blob := range blobs {
		out[id] = base64.StdEncoding.EncodeToString(blob)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// indexPostInterval is the steady gap between index uploads from one address.
// indexPostBurst provides headroom for legacy clients and independent senders.
const (
	indexPostInterval = 30 * time.Second
	indexPostBurst    = 4
)

// indexReplaceInterval is the steady gap between different blobs from one
// member in one community. An identical blob does not spend this budget:
// it only refreshes the receipt time.
const (
	indexReplaceInterval = time.Minute
	indexReplaceBurst    = 2
)
