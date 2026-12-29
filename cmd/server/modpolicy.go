//go:build linux

package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"f2f/internal/protocol"
)

const (
	maxModPromptRunes = protocol.MaxModPromptRunes
	maxModBody        = 16 * 1024
)

// modSignPayload binds the level and the prompt into the signed bytes.
// The level is a single token, so a newline can separate it from a prompt that itself contains newlines.
func modSignPayload(level, prompt string) string {
	return protocol.ModSignPayload(level, prompt)
}

// validModLevel accepts the four text-policy levels the server already applies.
func validModLevel(level string) bool {
	return protocol.ValidModLevel(level)
}

// readCommunityMod returns the community policy to its moderator.
func (s *Server) readCommunityMod(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
	pub, sig, keyOK := parsePeerKey(q.Get("public_key"), q.Get("signature"))
	communitySig, communityErr := base64.StdEncoding.DecodeString(q.Get("community_signature"))
	if err != nil || !keyOK || communityErr != nil {
		s.denyMod(w, r, cid)
		return
	}
	c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("mod-read"), sig, communitySig, pub)
	if !ok {
		return
	}
	c.mu.RLock()
	if reason, status := s.moderatorPolicyLocked(c, cid, peerID); status != 0 {
		c.mu.RUnlock()
		http.Error(w, reason, status)
		return
	}
	level, prompt, _, err := s.store.GetModPolicy(cid, "")
	if err != nil {
		c.mu.RUnlock()
		http.Error(w, "mod store", http.StatusInternalServerError)
		return
	}
	c.mu.RUnlock()
	if !validModLevel(level) {
		level = "off"
	}
	writeHookJSON(w, map[string]string{
		"level":  level,
		"prompt": prompt,
	})
}

// writeCommunityMod stores a new level and prompt for one community.
func (s *Server) writeCommunityMod(w http.ResponseWriter, r *http.Request) {
	body, tooBig, err := readBody(r.Body, maxModBody)
	if err != nil || tooBig {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		Level       string `json:"level"`
		Prompt      string `json:"prompt"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if json.Unmarshal(body, &req) != nil || !validModLevel(req.Level) || !validModPrompt(req.Prompt) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	if !verifyModSignature(req.CommunityID, req.PeerID, req.PublicKey, req.Signature, req.Timestamp, modSignPayload(req.Level, req.Prompt)) {
		s.denyMod(w, r, req.CommunityID)
		return
	}
	if !s.ollama.Enabled() {
		http.Error(w, "ollama not configured", http.StatusForbidden)
		return
	}
	c := s.existingCommunity(req.CommunityID)
	if c == nil {
		http.Error(w, "not a current member", http.StatusForbidden)
		return
	}
	c.mu.Lock()
	if reason, status := s.moderatorPolicyLocked(c, req.CommunityID, req.PeerID); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	if err := s.store.SetCommunityModPolicy(req.CommunityID, req.Level, req.Prompt); err != nil {
		c.mu.Unlock()
		http.Error(w, "mod store", http.StatusInternalServerError)
		return
	}
	c.mu.Unlock()
	s.clearFailures(clientIP(r), req.CommunityID)
	log.Printf("community %s mod level=%s by creator", hookShort(req.CommunityID), req.Level)
	w.WriteHeader(http.StatusNoContent)
}

// moderatorPolicyLocked checks the moderator role, ban state, and current
// presence while the caller holds c.mu. Keeping the check in that critical
// section makes a concurrent creator transfer, kick, or leave unable to
// invalidate the authorization between the check and the requested write.
func (s *Server) moderatorPolicyLocked(c *Community, cid, peerID string) (string, int) {
	if s.store == nil {
		return "mod store", http.StatusInternalServerError
	}
	if c == nil {
		return "not a current member", http.StatusForbidden
	}
	if s.creatorLocked(c, cid) != peerID {
		return "not moderator", http.StatusForbidden
	}
	storedBan, err := s.store.IsBanned(cid, peerID)
	if err != nil {
		return "mod store", http.StatusInternalServerError
	}
	if c.banned[peerID] || storedBan {
		return "banned", http.StatusForbidden
	}
	if !peerPresenceCurrent(c.peers[peerID], time.Now().Unix()) {
		return "not a current member", http.StatusForbidden
	}
	return "", 0
}

// moderatorPolicy allows the action only for the current moderator, and not when that peer is banned.
// Write handlers that mutate state must instead hold c.mu and call
// moderatorPolicyLocked so the check remains valid through the mutation.
func (s *Server) moderatorPolicy(w http.ResponseWriter, cid, peerID string) bool {
	c := s.existingCommunity(cid)
	if c == nil {
		http.Error(w, "not a current member", http.StatusForbidden)
		return false
	}
	c.mu.RLock()
	reason, status := s.moderatorPolicyLocked(c, cid, peerID)
	c.mu.RUnlock()
	if status != 0 {
		http.Error(w, reason, status)
		return false
	}
	return true
}

// validModPrompt rejects a missing encoding or a policy longer than the stored cap.
func validModPrompt(prompt string) bool {
	return utf8.ValidString(prompt) && !strings.ContainsRune(prompt, 0) && utf8.RuneCountInString(prompt) <= maxModPromptRunes
}

// verifyModSignature checks the peer key and the exact policy bytes.
func verifyModSignature(communityID, peerID, publicKey, signature string, ts int64, payload string) bool {
	if !validPeerID(peerID) || communityID == "" {
		return false
	}
	pubBytes, err := base64.StdEncoding.DecodeString(publicKey)
	sig, sigErr := base64.StdEncoding.DecodeString(signature)
	if err != nil || sigErr != nil || len(pubBytes) != ed25519.PublicKeySize {
		return false
	}
	pub := ed25519.PublicKey(pubBytes)
	return signedPeer(pub, communityID, peerID, ts, []byte(payload), sig)
}

// denyMod records a bad signature when the community id is long enough to log.
// A missing id must not be sliced.
func (s *Server) denyMod(w http.ResponseWriter, r *http.Request, cid string) {
	if len(cid) < 8 {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	s.failAuth(w, r, cid)
}
