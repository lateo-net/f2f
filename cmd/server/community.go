package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"f2f/internal/protocol"
)

// powChallengeTTL is how long a server-issued creation challenge stays valid.
// Solving the puzzle takes seconds, not minutes, so three minutes is enough
// for a slow machine and short enough that harvested challenges die quickly.
const powChallengeTTL = 3 * time.Minute

// issueChallenge stores a fresh random challenge and returns its hex form.
func (s *Server) issueChallenge() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	challenge := hex.EncodeToString(buf)
	s.mu.Lock()
	if s.powChallenges == nil {
		s.powChallenges = make(map[string]time.Time)
	}
	s.powChallenges[challenge] = time.Now().Add(powChallengeTTL)
	s.mu.Unlock()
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

// canCreate reports whether this IP is still under the daily community-creation cap.
func (s *Server) canCreate(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createCount == nil {
		s.createCount = make(map[string][]int64)
	}
	now := time.Now().Unix()
	dayAgo := now - 86400
	var recent []int64
	for _, ts := range s.createCount[ip] {
		if ts > dayAgo {
			recent = append(recent, ts)
		}
	}
	s.createCount[ip] = recent
	limit := s.maxCreates
	if limit <= 0 {
		limit = defaultDailyCreates
	}
	return len(recent) < limit
}

// recordCreate counts one successful community creation for this IP.
func (s *Server) recordCreate(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createCount == nil {
		s.createCount = make(map[string][]int64)
	}
	s.createCount[ip] = append(s.createCount[ip], time.Now().Unix())
}

// validateSecretStrength is the server check for a new community secret.
// It requires 24 characters and a letter. The client also requires a digit
// when the passphrase is shorter than 32 characters.
func validateSecretStrength(secret string) error {
	if len([]rune(secret)) < 24 {
		return fmt.Errorf("secret too short (min 24)")
	}
	hasLetter := false
	for _, r := range secret {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			hasLetter = true
			break
		}
	}
	if !hasLetter {
		return fmt.Errorf("secret must contain letters")
	}
	return nil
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
	challenge, err := s.issueChallenge()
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
		Name      string `json:"name"`
		Secret    string `json:"secret"`
		PeerID    string `json:"peer_id"`
		Timestamp int64  `json:"timestamp"`
		Signature string `json:"signature"`
		PublicKey string `json:"public_key"`
	}
	if err := decodeCappedJSON(r, 8192, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	if !s.canCreate(ip) {
		http.Error(w, "too many communities created from this IP", http.StatusTooManyRequests)
		return
	}
	if err := validateSecretStrength(req.Secret); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// The challenge must be one this server just issued. A client-chosen
	// challenge would let someone solve once and replay the headers.
	challenge := r.Header.Get("X-PoW-Challenge")
	nonce := r.Header.Get("X-PoW-Nonce")
	if len(challenge) == 0 || len(challenge) > 64 || len(nonce) == 0 || len(nonce) > 32 ||
		!protocol.VerifyPoW(challenge, nonce, protocol.PowDifficulty) {
		http.Error(w, "proof-of-work required", http.StatusBadRequest)
		return
	}
	if !s.consumeChallenge(challenge) {
		http.Error(w, "challenge expired or already used", http.StatusBadRequest)
		return
	}
	// Compute CommunityID and mark as approved. Secret is discarded immediately.
	cid := protocol.CommunityID(req.Name, req.Secret)
	// A signed create names the creator immediately. Without a signature the
	// first presence still claims an empty creator, as older clients did.
	var claimed string
	if req.PeerID != "" || req.Signature != "" || req.PublicKey != "" {
		pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
		if !ok || !signedPeer(pub, cid, req.PeerID, req.Timestamp, []byte(req.Name), sig) {
			s.rejectSig(w, r, cid)
			return
		}
		claimed = req.PeerID
	}
	c := s.getOrCreate(cid)
	c.mu.Lock()
	fresh := c.creator == ""
	if fresh && claimed != "" {
		c.creator = claimed
	}
	c.mu.Unlock()
	if fresh && claimed != "" {
		if err := s.store.SetCreator(cid, claimed); err != nil {
			log.Printf("community %s creator: %v", cid[:8], err)
		} else {
			log.Printf("community %s creator set to %s", cid[:8], claimed[:8])
		}
	} else if fresh {
		log.Printf("community %s approved (secret discarded)", cid[:8])
	}
	if fresh {
		s.recordCreate(ip)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"community_id": cid,
		"status":       "approved",
	})
	// req.Secret is now out of scope and will be GC'd
}
