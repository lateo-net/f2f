package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"f2f/internal/protocol"
)

const (
	maxModPromptRunes = 2048
	maxModBody        = 16 * 1024
)

// modSignPayload binds the level and the prompt into the signed bytes.
// The level is a single token, so a newline can separate it from a prompt that itself contains newlines.
func modSignPayload(level, prompt string) string {
	return level + "\n" + prompt
}

// validModLevel accepts the four text-policy levels the server already applies.
func validModLevel(level string) bool {
	switch level {
	case "off", "warn", "censor", "ban":
		return true
	default:
		return false
	}
}

// readCommunityMod returns the community policy to its moderator.
func (s *Server) readCommunityMod(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
	if err != nil || !verifyModSignature(cid, peerID, q.Get("public_key"), q.Get("signature"), ts, "mod-read") {
		s.denyMod(w, r, cid)
		return
	}
	if !s.moderatorPolicy(w, cid, peerID) {
		return
	}
	level := s.store.GetSetting("mod_"+cid, "off")
	if !validModLevel(level) {
		level = "off"
	}
	writeHookJSON(w, map[string]string{
		"level":  level,
		"prompt": s.store.GetSetting("modprompt_"+cid, ""),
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
	if !verifyModSignature(req.CommunityID, req.PeerID, req.PublicKey, req.Signature, req.Timestamp, modSignPayload(req.Level, req.Prompt)) {
		s.denyMod(w, r, req.CommunityID)
		return
	}
	if !s.moderatorPolicy(w, req.CommunityID, req.PeerID) {
		return
	}
	if !s.ollama.Enabled() {
		http.Error(w, "ollama not configured", http.StatusForbidden)
		return
	}
	if err := s.store.SetSetting("mod_"+req.CommunityID, req.Level); err != nil {
		http.Error(w, "mod store", http.StatusInternalServerError)
		return
	}
	if err := s.store.SetSetting("modprompt_"+req.CommunityID, req.Prompt); err != nil {
		http.Error(w, "mod store", http.StatusInternalServerError)
		return
	}
	log.Printf("community %s mod level=%s by creator", hookShort(req.CommunityID), req.Level)
	w.WriteHeader(http.StatusNoContent)
}

// moderatorPolicy allows the action only for the current moderator, and not when that peer is banned.
func (s *Server) moderatorPolicy(w http.ResponseWriter, cid, peerID string) bool {
	if s.store == nil {
		http.Error(w, "mod store", http.StatusInternalServerError)
		return false
	}
	if !s.isCreator(cid, peerID) {
		http.Error(w, "not moderator", http.StatusForbidden)
		return false
	}
	if s.peerBanned(cid, peerID) {
		http.Error(w, "banned", http.StatusForbidden)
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
	return protocol.Verify(ed25519.PublicKey(pubBytes), communityID, peerID, ts, []byte(payload), sig)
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
