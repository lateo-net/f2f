//go:build linux

package main

import (
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"f2f/internal/protocol"
	"golang.org/x/time/rate"
)

const maxModerateRunes = 4096

// validModerateText accepts the prose a client asks the model to judge.
// The cap matches the wall prose. A missing encoding or a NUL is refused.
func validModerateText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0) &&
		strings.TrimSpace(text) != "" && utf8.RuneCountInString(text) <= maxModerateRunes
}

// moderateVerdictTail is appended after the administrator's rule.
// It fixes the polarity (YES means the message is allowed) and tells a small
// model not to invent bans that the rule does not state. Doubt stays allowed.
const moderateVerdictTail = "Applique uniquement cette règle. N'ajoute aucune autre interdiction. En cas de doute, YES. Réponds par un seul mot : YES si le message respecte la règle, NO s'il la viole clairement."

// modelSaysNo reports a refusal from the first word of the reply.
// The prompt asks for one word, YES or NO. A French model often answers NON.
// Only that first word counts: a later NON, or NOTICE and NOT, is not a refusal.
// An empty or unclear reply is allowed.
func modelSaysNo(reply string) bool {
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return false
	}
	field := reply
	if i := strings.IndexAny(reply, " \t\r\n"); i >= 0 {
		field = reply[:i]
	}
	field = strings.TrimFunc(field, func(r rune) bool {
		return !unicode.IsLetter(r)
	})
	switch strings.ToUpper(field) {
	case "NO", "NON":
		return true
	default:
		return false
	}
}

// allowModerate bounds POST /v1/moderate-text.
// One request every two seconds per address, with a burst of four,
// leaves room for a wall post and still stops one address from keeping the model busy.
// This budget is not the index budget.
func (s *Server) allowModerate(ip string) bool {
	return s.allowLimiter(&s.modTextLimit, ip, rate.Every(2*time.Second), 4)
}

// silenceFor returns the configured kick/silence duration, with a safe default
// for servers constructed directly in tests or by older integrations.
func (s *Server) silenceFor() time.Duration {
	if s.silenceDuration > 0 {
		return s.silenceDuration
	}
	return 30 * time.Minute
}

// handleMod applies one signed kick, ban, or related moderation action.
func (s *Server) handleMod(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"` // actor
		Target      string `json:"target"`  // peer to kick/ban
		Action      string `json:"action"`  // "kick" or "ban"
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if err := decodeCappedJSON(r, 8192, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	payload := []byte(req.Action + "|" + req.Target)
	if !ok || !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	s.mu.RLock()
	c, ok := s.communities[req.CommunityID]
	s.mu.RUnlock()
	if !ok {
		http.Error(w, "no such community", http.StatusNotFound)
		return
	}
	if s.store == nil {
		http.Error(w, "moderation store unavailable", http.StatusInternalServerError)
		return
	}
	c.mu.Lock()
	unlock := true
	defer func() {
		if unlock {
			c.mu.Unlock()
		}
	}()
	if reason, status := s.moderatorPolicyLocked(c, req.CommunityID, req.PeerID); status != 0 {
		http.Error(w, reason, status)
		return
	}
	if req.Target == s.creatorLocked(c, req.CommunityID) {
		http.Error(w, "cannot moderate moderator", http.StatusBadRequest)
		return
	}
	switch req.Action {
	case "kick":
		// Kick and silence share one deadline. The peer is disconnected now and
		// cannot establish a new presence until that deadline expires.
		if c.silenced == nil {
			c.silenced = make(map[string]int64)
		}
		until := time.Now().Add(s.silenceFor()).Unix()
		c.silenced[req.Target] = until
		delete(c.peers, req.Target)
		delete(c.signals, req.Target)
		removeVoicePeerLocked(c, req.Target)
		forgetClaimAnnounceLocked(c, req.Target)
		log.Printf("kick %s from %s by %s (silenced until %d)", shortID(req.Target), shortID(req.CommunityID), shortID(req.PeerID), until)
		s.publishPeerLocked(c, peerEvent{PeerID: req.Target, Online: false})
		unlock = false
		c.mu.Unlock()
	case "ban":
		if err := s.store.Ban(req.CommunityID, req.Target); err != nil {
			http.Error(w, "ban failed", http.StatusInternalServerError)
			return
		}
		delete(c.peers, req.Target)
		delete(c.signals, req.Target)
		removeVoicePeerLocked(c, req.Target)
		forgetClaimAnnounceLocked(c, req.Target)
		c.banned[req.Target] = true
		log.Printf("ban %s from %s by %s", shortID(req.Target), shortID(req.CommunityID), shortID(req.PeerID))
		s.publishPeerLocked(c, peerEvent{PeerID: req.Target, Online: false})
		unlock = false
		c.mu.Unlock()
	case "unban":
		target := req.Target
		if !validPeerID(target) {
			http.Error(w, "invalid peer prefix", http.StatusBadRequest)
			return
		}
		// Full peer identifiers are 64 hexadecimal characters. Shorter
		// targets are UI prefixes and must resolve to exactly one banned
		// peer; using the current creator's length here would make the
		// prefix behavior depend on unrelated role state.
		if len(target) < 64 {
			matches := make([]string, 0, 1)
			for id := range c.banned {
				if strings.HasPrefix(strings.ToLower(id), strings.ToLower(target)) {
					matches = append(matches, id)
				}
			}
			if len(matches) != 1 {
				if len(matches) > 1 {
					http.Error(w, "ambiguous peer prefix", http.StatusConflict)
				} else {
					http.Error(w, "peer is not banned", http.StatusNotFound)
				}
				return
			}
			target = matches[0]
		}
		if !c.banned[target] {
			http.Error(w, "peer is not banned", http.StatusNotFound)
			return
		}
		if err := s.store.Unban(req.CommunityID, target); err != nil {
			http.Error(w, "unban failed", http.StatusInternalServerError)
			return
		}
		delete(c.banned, target)
		log.Printf("unban %s from %s by %s", target[:min(8, len(target))], req.CommunityID[:min(8, len(req.CommunityID))], req.PeerID[:min(8, len(req.PeerID))])
	case "silence":
		if c.silenced == nil {
			c.silenced = make(map[string]int64)
		}
		until := time.Now().Add(s.silenceFor()).Unix()
		c.silenced[req.Target] = until
		log.Printf("silence %s until %d", shortID(req.Target), until)
	case "unsilence":
		delete(c.silenced, req.Target)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
	if unlock {
		c.mu.Unlock()
		unlock = false
	}
	s.clearFailures(clientIP(r), req.CommunityID)
	w.WriteHeader(http.StatusNoContent)
}

// modRank orders moderation levels from off to ban.
func modRank(level string) int {
	return protocol.ModRank(level)
}

// strictest returns the stronger of two moderation levels.
func strictest(a, b string) string {
	if modRank(a) >= modRank(b) {
		return a
	}
	return b
}

// handleSetCommunityMod reads or writes the community text policy.
// GET returns the level and the prompt. POST replaces them.
// The signature covers both fields, and the prompt is never logged.
func (s *Server) handleSetCommunityMod(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.readCommunityMod(w, r)
	case http.MethodPost:
		s.writeCommunityMod(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleModerateText asks the model whether one text is allowed.
func (s *Server) handleModerateText(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// The text is capped with the wall prose (maxModerateRunes) plus the signature fields.
	body, tooBig, err := readBody(r.Body, 48*1024)
	if err != nil || tooBig {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var req struct {
		Text               string `json:"text"`
		Purpose            string `json:"purpose"`
		CommunityID        string `json:"community_id"`
		PeerID             string `json:"peer_id"`
		Timestamp          int64  `json:"timestamp"`
		Signature          string `json:"signature"`
		PublicKey          string `json:"public_key"`
		CommunitySignature string `json:"community_signature"`
	}
	if json.Unmarshal(body, &req) != nil || !validModerateText(req.Text) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	cid := req.CommunityID
	if req.Purpose != "post" && req.Purpose != "report" {
		http.Error(w, "bad purpose", http.StatusBadRequest)
		return
	}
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
	payload := protocol.ModeratePurposePayload(req.Text, req.Purpose)
	// Membership is required before the model runs. The community proof binds
	// the same text hash as the peer signature.
	if _, ok := s.authorizeCommunityRead(w, r, cid, req.PeerID, req.Timestamp, []byte(payload), sig, communitySig, pub); !ok {
		return
	}
	if !s.allowModerate(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}

	if s.store == nil {
		http.Error(w, "moderation store unavailable", http.StatusInternalServerError)
		return
	}
	commLevel, commPrompt, adminPrompt, err := s.store.GetModPolicy(cid, "Refuse only explicit sex, violence, threats, and hate. Everything else is allowed, including announcements and jokes.")
	if err != nil {
		http.Error(w, "moderation store", http.StatusInternalServerError)
		return
	}
	effective := strictest(s.modLevel, commLevel)

	// choose the prompt from the stricter source
	policyPrompt := adminPrompt
	if modRank(commLevel) > modRank(s.modLevel) && commPrompt != "" {
		policyPrompt = commPrompt
	} else if commPrompt != "" && modRank(commLevel) == modRank(s.modLevel) {
		// same level: concatenate both sensitivities
		policyPrompt = adminPrompt + "\nAdditionally: " + commPrompt
	}

	action := "allow"
	reason := ""
	rank := modRank(effective)
	switch {
	case rank > 0 && s.ollama != nil && s.ollama.Enabled() && s.ollama.Up():
		// The message is appended for the model only. It is not written to the log.
		// The rule stays the administrator's. The tail only fixes polarity:
		// a small model otherwise answers NO for an ordinary announcement.
		prompt := policyPrompt + "\n\n" + moderateVerdictTail + "\nMessage: " + req.Text
		if !s.takeBotSlot(w, r) {
			return
		}
		reply, err := s.ollama.GenerateShort(prompt)
		s.releaseBotSlot()
		if err != nil {
			action = "unavailable"
			break
		}
		if modelSaysNo(reply) {
			action = effective
			reason = "ne respecte pas la politique définie"
		}
	case rank > 0 && s.ollama != nil && s.ollama.Enabled():
		// The address is set but the service has not answered. Do not guess with keywords.
		action = "unavailable"
	case rank > 0 && containsBad(req.Text):
		action = effective
		reason = "mot-clé détecté"
	}
	if action == "ban" && req.Purpose == "post" && cid != "" {
		c := s.existingCommunity(cid)
		if c == nil {
			// With no loaded community there is no admission to recheck. Keep
			// the creator exception, but never turn this into a new community.
			if req.PeerID != s.creatorPeer(cid) && !s.admit(w, c, req.PeerID) {
				return
			}
		} else {
			c.mu.Lock()
			creator := s.creatorLocked(c, cid)
			if creator != req.PeerID {
				if reason, status := s.admissionErrorLocked(c, req.PeerID, time.Now().Unix()); status != 0 {
					c.mu.Unlock()
					http.Error(w, reason, status)
					return
				}
				if err := s.store.BanWallPoster(cid, req.PeerID); err != nil {
					c.mu.Unlock()
					http.Error(w, "wall restriction unavailable", http.StatusInternalServerError)
					return
				}
			}
			c.mu.Unlock()
		}
	}

	if action != "allow" && len(cid) >= 8 {
		log.Printf("moderate %s action=%s", shortID(cid), action)
	}
	out := map[string]string{
		"action":    action,
		"reason":    reason,
		"level":     effective,
		"admin":     s.modLevel,
		"community": commLevel,
	}
	// A warn publishes the post. The ticket lets that same member ask the
	// server to append a report signed by the bot. Censor and ban do not
	// publish, so they do not open a report. A keyword fallback is not a
	// model judgement and does not receive a ticket.
	if action == "warn" && req.Purpose == "post" && s.ollama != nil && s.ollama.Enabled() && s.ollama.Up() {
		if ticket := s.issueBotTicket(cid, req.PeerID); ticket != "" {
			out["ticket"] = ticket
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// containsBad reports a prototype keyword hit.
func containsBad(text string) bool {
	// very simple keyword list for prototype
	bad := []string{"spam", "insulte", "hate"}
	lower := strings.ToLower(text)
	for _, w := range bad {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}
