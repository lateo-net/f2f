package main

import (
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
	s.mu.Lock()
	if s.modTextLimit == nil {
		s.modTextLimit = map[string]*rate.Limiter{}
	}
	lim, ok := s.modTextLimit[ip]
	if !ok {
		lim = rate.NewLimiter(rate.Every(2*time.Second), 4)
		s.modTextLimit[ip] = lim
	}
	s.mu.Unlock()
	return lim.Allow()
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
	if len(req.CommunityID) >= 8 && !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	payload := []byte(req.Action + "|" + req.Target)
	if !ok || !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	if len(req.CommunityID) >= 8 {
		s.clearFailures(clientIP(r), req.CommunityID)
	}

	s.mu.RLock()
	c, ok := s.communities[req.CommunityID]
	s.mu.RUnlock()
	if !ok {
		http.Error(w, "no such community", http.StatusNotFound)
		return
	}
	c.mu.Lock()
	unlock := true
	defer func() {
		if unlock {
			c.mu.Unlock()
		}
	}()
	if c.creator != req.PeerID {
		http.Error(w, "not moderator", http.StatusForbidden)
		return
	}
	if req.Target == c.creator {
		http.Error(w, "cannot moderate moderator", http.StatusBadRequest)
		return
	}
	switch req.Action {
	case "kick":
		delete(c.peers, req.Target)
		log.Printf("kick %s from %s by %s", req.Target[:8], req.CommunityID[:8], req.PeerID[:8])
		unlock = false
		c.mu.Unlock()
		s.publishPeer(c, peerEvent{PeerID: req.Target, Online: false})
	case "ban":
		delete(c.peers, req.Target)
		c.banned[req.Target] = true
		s.store.Ban(req.CommunityID, req.Target)
		log.Printf("ban %s from %s by %s", req.Target[:8], req.CommunityID[:8], req.PeerID[:8])
		unlock = false
		c.mu.Unlock()
		s.publishPeer(c, peerEvent{PeerID: req.Target, Online: false})
	case "unban":
		target := req.Target
		if !validPeerID(target) {
			http.Error(w, "invalid peer prefix", http.StatusBadRequest)
			return
		}
		if len(target) < len(c.creator) {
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
		until := time.Now().Add(30 * time.Minute).Unix()
		c.silenced[req.Target] = until
		log.Printf("silence %s until %d", req.Target[:8], until)
	case "unsilence":
		delete(c.silenced, req.Target)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
		return
	}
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
		Text        string `json:"text"`
		Purpose     string `json:"purpose"`
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if json.Unmarshal(body, &req) != nil || !validModerateText(req.Text) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	cid := req.CommunityID
	if len(cid) >= 8 && !s.checkAuthAllowed(w, r, cid) {
		return
	}
	if req.Purpose != "post" && req.Purpose != "report" {
		http.Error(w, "bad purpose", http.StatusBadRequest)
		return
	}
	if !verifyModSignature(cid, req.PeerID, req.PublicKey, req.Signature, req.Timestamp, protocol.ModeratePurposePayload(req.Text, req.Purpose)) {
		s.denyMod(w, r, cid)
		return
	}
	if !s.allowModerate(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}

	commLevel := s.store.GetSetting("mod_"+cid, "off")
	commPrompt := s.store.GetSetting("modprompt_"+cid, "")
	adminPrompt := s.store.GetSetting("mod_prompt", "Refuse only explicit sex, violence, threats, and hate. Everything else is allowed, including announcements and jokes.")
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
		reply, err := s.ollama.GenerateShort(prompt)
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
	if action == "ban" && req.Purpose == "post" && cid != "" && req.PeerID != s.creatorPeer(cid) {
		if !s.admit(w, s.existingCommunity(cid), req.PeerID) {
			return
		}
		if err := s.store.BanWallPoster(cid, req.PeerID); err != nil {
			http.Error(w, "wall restriction unavailable", http.StatusInternalServerError)
			return
		}
	}

	if action != "allow" && len(cid) >= 8 {
		log.Printf("moderate %s action=%s", cid[:8], action)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"action":    action,
		"reason":    reason,
		"level":     effective,
		"admin":     s.modLevel,
		"community": commLevel,
	})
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
