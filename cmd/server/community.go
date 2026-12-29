//go:build linux

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
	"golang.org/x/time/rate"
)

// powChallengeTTL is how long a server-issued creation challenge stays valid.
// Solving the puzzle takes seconds, not minutes, so three minutes is enough
// for a slow machine and short enough that harvested challenges die quickly.
const (
	powChallengeTTL      = 3 * time.Minute
	maxPowChallenges     = 1024
	powChallengeInterval = time.Second
	powChallengeBurst    = 4
	powLimiterShards     = 256
)

var errPowChallengeFull = errors.New("proof-of-work challenge cache is full")

// issueChallenge stores a fresh random challenge and returns its hex form.
// Expired entries are removed first; a full live cache refuses new challenges
// rather than allowing an unauthenticated caller to grow the map without bound.
func (s *Server) issueChallenge() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	challenge := hex.EncodeToString(buf)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.powChallenges == nil {
		s.powChallenges = make(map[string]time.Time)
	}
	now := time.Now()
	for ch, exp := range s.powChallenges {
		if !now.Before(exp) {
			delete(s.powChallenges, ch)
		}
	}
	if len(s.powChallenges) >= maxPowChallenges {
		return "", errPowChallengeFull
	}
	s.powChallenges[challenge] = now.Add(powChallengeTTL)
	return challenge, nil
}

// consumeChallenge deletes a challenge and reports whether it was still valid.
// A second call for the same value returns false, so one solution pays for one creation.
func (s *Server) consumeChallenge(challenge string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.powChallenges == nil {
		return false
	}
	exp, ok := s.powChallenges[challenge]
	if !ok {
		return false
	}
	delete(s.powChallenges, challenge)
	return time.Now().Before(exp)
}

// pruneChallenges drops challenges whose deadline has passed.
func (s *Server) pruneChallenges(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch, exp := range s.powChallenges {
		if !now.Before(exp) {
			delete(s.powChallenges, ch)
		}
	}
}

// defaultDailyCreates is how many communities one address may create in a day.
const defaultDailyCreates = 4

// recentCreatesLocked returns the timestamps still inside the daily window.
// The caller must hold s.mu for writing.
func (s *Server) recentCreatesLocked(ip string, now int64) []int64 {
	dayAgo := now - 86400
	recent := s.createCount[ip][:0]
	for _, ts := range s.createCount[ip] {
		if ts > dayAgo {
			recent = append(recent, ts)
		}
	}
	return recent
}

// pruneCreateCountLocked removes creation timestamps outside the daily window
// and drops empty address entries. The caller must hold s.mu for writing.
func (s *Server) pruneCreateCountLocked(now int64) {
	dayAgo := now - 86400
	for ip, stamps := range s.createCount {
		recent := stamps[:0]
		for _, ts := range stamps {
			if ts > dayAgo {
				recent = append(recent, ts)
			}
		}
		if len(recent) == 0 {
			delete(s.createCount, ip)
		} else {
			s.createCount[ip] = recent
		}
	}
}

// canCreate reports whether this IP is still under the daily community-creation cap.
func (s *Server) canCreate(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createCount == nil {
		s.createCount = make(map[string][]int64)
	}
	now := time.Now().Unix()
	if _, exists := s.createCount[ip]; !exists {
		s.pruneCreateCountLocked(now)
		if len(s.createCount) >= maxCreateCountEntries {
			return false
		}
	}
	recent := s.recentCreatesLocked(ip, now)
	if len(recent) == 0 {
		delete(s.createCount, ip)
	} else {
		s.createCount[ip] = recent
	}
	limit := s.maxCreates
	if limit <= 0 {
		limit = defaultDailyCreates
	}
	return len(recent) < limit
}

// recordCreate counts one successful community creation for this IP. The
// per-address slice is capped at the configured daily limit; reserveCreate is
// the atomic path used by the HTTP handler.
func (s *Server) recordCreate(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createCount == nil {
		s.createCount = make(map[string][]int64)
	}
	now := time.Now().Unix()
	if _, exists := s.createCount[ip]; !exists {
		s.pruneCreateCountLocked(now)
		if len(s.createCount) >= maxCreateCountEntries {
			return
		}
	}
	recent := s.recentCreatesLocked(ip, now)
	limit := s.maxCreates
	if limit <= 0 {
		limit = defaultDailyCreates
	}
	if len(recent) < limit {
		s.createCount[ip] = append(recent, now)
	} else {
		s.createCount[ip] = recent
	}
}

// reserveCreate atomically checks and consumes one daily creation slot. The
// returned timestamp lets the caller release the slot if creation fails.
func (s *Server) reserveCreate(ip string) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createCount == nil {
		s.createCount = make(map[string][]int64)
	}
	now := time.Now().Unix()
	if _, exists := s.createCount[ip]; !exists {
		s.pruneCreateCountLocked(now)
		if len(s.createCount) >= maxCreateCountEntries {
			return 0, false
		}
	}
	recent := s.recentCreatesLocked(ip, now)
	limit := s.maxCreates
	if limit <= 0 {
		limit = defaultDailyCreates
	}
	if len(recent) >= limit {
		if len(recent) == 0 {
			delete(s.createCount, ip)
		} else {
			s.createCount[ip] = recent
		}
		return 0, false
	}
	s.createCount[ip] = append(recent, now)
	return now, true
}

// releaseCreate returns one reservation made by reserveCreate. It removes a
// single matching timestamp and drops empty per-address entries.
func (s *Server) releaseCreate(ip string, reservation int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recent := s.createCount[ip]
	for i := len(recent) - 1; i >= 0; i-- {
		if recent[i] == reservation {
			recent = append(recent[:i], recent[i+1:]...)
			break
		}
	}
	if len(recent) == 0 {
		delete(s.createCount, ip)
	} else {
		s.createCount[ip] = recent
	}
}

// powChallengeSlot maps an address to one of a fixed set of limiter buckets.
// Hashing bounds memory use even for a distributed unauthenticated flood;
// collisions can only make the limit stricter.
func powChallengeSlot(ip string) int {
	sum := sha256.Sum256([]byte(ip))
	return int(sum[0])
}

// allowPowChallenge bounds challenge issuance per address bucket. The burst
// lets a client start, while the sustained rate prevents one address from
// filling the shared challenge cache faster than it expires.
func (s *Server) allowPowChallenge(ip string) bool {
	slot := powChallengeSlot(ip)
	s.mu.Lock()
	if s.powLimiters[slot] == nil {
		s.powLimiters[slot] = rate.NewLimiter(rate.Every(powChallengeInterval), powChallengeBurst)
	}
	lim := s.powLimiters[slot]
	s.mu.Unlock()
	return lim.Allow()
}

// handleCommunityChallenge issues a single-use proof-of-work challenge.
// The client must solve it before POST /v1/community/create will accept the community.
func (s *Server) handleCommunityChallenge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowCreate {
		http.Error(w, "community creation disabled by admin", http.StatusForbidden)
		return
	}
	if !s.allowPowChallenge(clientIP(r)) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	}
	challenge, err := s.issueChallenge()
	if errors.Is(err, errPowChallengeFull) {
		http.Error(w, "challenge cache is full", http.StatusTooManyRequests)
		return
	}
	if err != nil {
		http.Error(w, "challenge unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"challenge":  challenge,
		"difficulty": protocol.PowDifficulty,
		"expires_in": int(powChallengeTTL.Seconds()),
	})
}

// handleCreateCommunity records a new community after the proof of work.
// The request contains only public identifiers and the derived public key.
func (s *Server) handleCreateCommunity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowCreate {
		http.Error(w, "community creation disabled by admin", http.StatusForbidden)
		return
	}
	var req struct {
		CommunityID        string `json:"community_id"`
		CommunityPublicKey string `json:"community_public_key"`
		PeerID             string `json:"peer_id"`
		Timestamp          int64  `json:"timestamp"`
		Signature          string `json:"signature"`
		PublicKey          string `json:"public_key"`
	}
	if err := decodeCappedJSON(r, 8192, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.PeerID) {
		http.Error(w, "invalid community or peer id", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	communityKey, err := base64.StdEncoding.DecodeString(req.CommunityPublicKey)
	if err != nil || len(communityKey) != ed25519.PublicKeySize {
		http.Error(w, "bad community public key", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	// The challenge must be one this server just issued. A client-chosen
	// challenge would let someone solve once and replay the headers.
	challenge := r.Header.Get("X-PoW-Challenge")
	nonce := r.Header.Get("X-PoW-Nonce")
	if len(challenge) == 0 || len(challenge) > 64 || len(nonce) == 0 || len(nonce) > 32 ||
		!protocol.VerifyPoW(challenge, nonce, protocol.PowDifficulty) {
		http.Error(w, "proof-of-work required", http.StatusBadRequest)
		return
	}
	canonicalKey := base64.StdEncoding.EncodeToString(communityKey)
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok || !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte("create|"+canonicalKey), sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	// Keep a valid challenge available when the signature is bad, but consume
	// it before creation so two requests cannot spend the same proof.
	if !s.consumeChallenge(challenge) {
		http.Error(w, "challenge expired or already used", http.StatusBadRequest)
		return
	}
	reservation, ok := s.reserveCreate(ip)
	if !ok {
		http.Error(w, "too many communities created from this IP", http.StatusTooManyRequests)
		return
	}
	if _, err := s.createApprovedCommunity(req.CommunityID, req.PeerID, canonicalKey); err != nil {
		s.releaseCreate(ip, reservation)
		if errors.Is(err, errCommunityExists) {
			http.Error(w, "community exists", http.StatusConflict)
			return
		}
		log.Printf("community %s creation failed: %v", shortID(req.CommunityID), err)
		http.Error(w, "could not create community", http.StatusInternalServerError)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)
	log.Printf("community %s approved for %s", shortID(req.CommunityID), shortID(req.PeerID))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"community_id": req.CommunityID,
		"status":       "approved",
	})
}

// migrateCommunityKey performs the legacy key rotation without publishing a
// community for a rejected request. The server lock keeps local presence and
// role changes out while the persisted state and an optional active copy are
// checked and updated; the community lock preserves the established lock order.
func (s *Server) migrateCommunityKey(cid, peerID, canonicalKey string) (string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var c *Community
	if c = s.communities[cid]; c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
	}
	persisted, err := s.readCommunity(cid)
	if err != nil {
		if errors.Is(err, storage.ErrCommunityNotFound) {
			return "community not found", http.StatusNotFound
		}
		return "community unavailable", http.StatusInternalServerError
	}
	if persisted.creator == "" || persisted.creator != peerID {
		return "only the creator can migrate", http.StatusForbidden
	}
	if persisted.communityKey != "" {
		return "community key is already migrated", http.StatusConflict
	}
	// A cached copy that disagrees with SQLite may belong to another process or
	// an interrupted update. Do not overwrite it or authorize from stale state.
	if c != nil && (c.creator != persisted.creator || c.communityKey != persisted.communityKey) {
		return "community state changed", http.StatusConflict
	}
	if err := s.store.MigrateCommunityPublicKey(cid, peerID, canonicalKey); err != nil {
		switch {
		case errors.Is(err, storage.ErrCommunityAlreadyMigrated):
			return "community key is already migrated", http.StatusConflict
		case errors.Is(err, storage.ErrCommunityCreatorChanged):
			return "only the creator can migrate", http.StatusForbidden
		case errors.Is(err, storage.ErrCommunityNotFound):
			return "community not found", http.StatusNotFound
		default:
			log.Printf("community %s key migration failed: %v", shortID(cid), err)
			return "could not migrate community", http.StatusInternalServerError
		}
	}
	if c != nil {
		c.communityKey = canonicalKey
	} else {
		if s.communities == nil {
			s.communities = make(map[string]*Community)
		}
		s.communities[cid] = newCommunity(persisted.creator, canonicalKey, persisted.banned)
	}
	return "", 0
}

// handleMigrateCommunity lets the persisted creator rotate a legacy community's
// public key. The signature covers the replacement key, so it cannot be swapped.
func (s *Server) handleMigrateCommunity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CommunityID        string `json:"community_id"`
		CommunityPublicKey string `json:"community_public_key"`
		PeerID             string `json:"peer_id"`
		Timestamp          int64  `json:"timestamp"`
		Signature          string `json:"signature"`
		PublicKey          string `json:"public_key"`
	}
	if err := decodeCappedJSON(r, 8192, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.PeerID) {
		http.Error(w, "invalid community or peer id", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	communityKey, err := base64.StdEncoding.DecodeString(req.CommunityPublicKey)
	if err != nil || len(communityKey) != ed25519.PublicKeySize {
		http.Error(w, "bad community public key", http.StatusBadRequest)
		return
	}
	canonicalKey := base64.StdEncoding.EncodeToString(communityKey)
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok || !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte("migrate|"+canonicalKey), sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	if reason, status := s.migrateCommunityKey(req.CommunityID, req.PeerID, canonicalKey); status != 0 {
		http.Error(w, reason, status)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)
	w.WriteHeader(http.StatusNoContent)
}
