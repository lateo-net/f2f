//go:build linux

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	hookTokenBytes  = 32
	hookTextRunes   = 512
	hookNameRunes   = 96
	hookURLMax      = 256
	hookRatePerHour = 16
	hookFailPerMin  = 32
	hookBodyMax     = 64 * 1024
	hookFailMapMax  = 4096
)

// handleCommunityHook is the signed moderator API for the workflow address.
// Payloads are hook|enable, hook|rotate, hook|disable, hook|status, and hook|pull.
// enable and rotate return a new token once. pull returns waiting notices and deletes them.
func (s *Server) handleCommunityHook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cid, peerID, payload, ok := s.readSignedRole(w, r)
	if !ok {
		return
	}
	action, found := strings.CutPrefix(payload, "hook|")
	if !found {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c := s.existingCommunity(cid)
	if c == nil {
		http.Error(w, "not a current member", http.StatusForbidden)
		return
	}
	c.mu.Lock()
	if reason, status := s.moderatorPolicyLocked(c, cid, peerID); status != 0 {
		c.mu.Unlock()
		http.Error(w, reason, status)
		return
	}
	if s.store == nil {
		c.mu.Unlock()
		http.Error(w, "hook store unavailable", http.StatusInternalServerError)
		return
	}
	// The administrator switch refuses new addresses and new notices.
	// Status and disable stay available so a moderator can clear a leftover address.
	if s.hooksDisabled && action != "disable" && action != "status" && action != "pull" {
		c.mu.Unlock()
		http.Error(w, "hooks disabled", http.StatusForbidden)
		return
	}
	if s.hooksDisabled && (action == "status" || action == "pull") {
		c.mu.Unlock()
		writeHookJSON(w, map[string]any{"enabled": false, "events": []any{}})
		return
	}
	switch action {
	case "enable", "rotate":
		token, hash, err := newHookToken()
		if err != nil {
			c.mu.Unlock()
			http.Error(w, "hook token", http.StatusInternalServerError)
			return
		}
		if err := s.store.SetHook(cid, hash); err != nil {
			c.mu.Unlock()
			http.Error(w, "hook store", http.StatusInternalServerError)
			return
		}
		c.mu.Unlock()
		log.Printf("hook %s address replaced", hookShort(cid))
		writeHookJSON(w, map[string]any{"enabled": true, "token": token})
	case "disable":
		if err := s.store.ClearHook(cid); err != nil {
			c.mu.Unlock()
			http.Error(w, "hook store", http.StatusInternalServerError)
			return
		}
		c.mu.Unlock()
		log.Printf("hook %s disabled", hookShort(cid))
		writeHookJSON(w, map[string]any{"enabled": false})
	case "status":
		on, err := s.store.HookEnabled(cid)
		if err != nil {
			c.mu.Unlock()
			http.Error(w, "hook store", http.StatusInternalServerError)
			return
		}
		c.mu.Unlock()
		writeHookJSON(w, map[string]any{"enabled": on})
	case "pull":
		on, err := s.store.HookEnabled(cid)
		if err != nil {
			c.mu.Unlock()
			http.Error(w, "hook store", http.StatusInternalServerError)
			return
		}
		events, err := s.store.TakeHooks(cid, 0)
		if err != nil {
			c.mu.Unlock()
			http.Error(w, "hook store", http.StatusInternalServerError)
			return
		}
		c.mu.Unlock()
		writeHookJSON(w, map[string]any{"enabled": on, "events": events})
	default:
		c.mu.Unlock()
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.clearFailures(clientIP(r), cid)
}

// handleHookIngest accepts a public workflow notice.
// The token in the path is never logged. The notice text is not logged either:
// it stays in SQLite only until the moderator's client publishes it on the wall.
func (s *Server) handleHookIngest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.store == nil {
		http.Error(w, "hook store unavailable", http.StatusInternalServerError)
		return
	}
	if s.hooksDisabled {
		http.NotFound(w, r)
		return
	}
	token := strings.TrimPrefix(r.URL.Path, "/v1/hook/")
	ip := clientIP(r)
	now := time.Now()
	if strings.Contains(token, "/") || !hookTokenOK(token) {
		s.rejectHook(w, r, ip, now)
		return
	}
	sum := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(sum[:])
	cid, err := s.store.HookCommunity(hash)
	if err != nil {
		http.Error(w, "hook store", http.StatusInternalServerError)
		return
	}
	if cid == "" {
		s.rejectHook(w, r, ip, now)
		return
	}
	body, tooBig, err := readBody(r.Body, hookBodyMax)
	if err != nil || tooBig {
		http.Error(w, "bad request", http.StatusRequestEntityTooLarge)
		return
	}
	text, keep := hookText(body)
	if text == "" {
		if keep || hookIgnored(body) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !s.allowHookEvent(cid, now) {
		log.Printf("hook %s rejected", hookShort(cid))
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	queuedID, queued, err := s.store.QueueHookEvent(hash, text)
	if err != nil || !queued {
		log.Printf("hook %s rejected", hookShort(cid))
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	log.Printf("hook %s queued", hookShort(queuedID))
	w.WriteHeader(http.StatusNoContent)
}

// rejectHook answers a guessed or malformed token.
// Past the per-address miss budget the answer is 429, otherwise 404.
// The log line has neither the token nor a community id.
func (s *Server) rejectHook(w http.ResponseWriter, r *http.Request, ip string, now time.Time) {
	log.Printf("hook rejected")
	if !s.noteHookMiss(ip, now) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	http.NotFound(w, r)
}

// peerBanned is true when this peer is banned in memory or in SQLite.
// A store error is treated as banned so a failing database does not open the action.
func (s *Server) peerBanned(cid, peerID string) bool {
	s.mu.RLock()
	c := s.communities[cid]
	s.mu.RUnlock()
	if c != nil {
		c.mu.RLock()
		banned := c.banned[peerID]
		c.mu.RUnlock()
		if banned {
			return true
		}
	}
	if s.store == nil {
		return false
	}
	banned, err := s.store.IsBanned(cid, peerID)
	return err != nil || banned
}

// newHookToken returns a fresh token and the hex SHA-256 stored in SQLite.
func newHookToken() (token, hash string, err error) {
	buf := make([]byte, hookTokenBytes)
	if _, err = rand.Read(buf); err != nil {
		return "", "", err
	}
	token = hex.EncodeToString(buf)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}

// hookTokenOK accepts the lowercase hex form this server generates.
func hookTokenOK(token string) bool {
	if len(token) < hookTokenBytes*2 || len(token) > 128 || len(token)%2 != 0 {
		return false
	}
	for _, r := range token {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f':
		default:
			return false
		}
	}
	return true
}

// writeHookJSON sends a moderator hook response. The caller must not log it:
// enable and rotate include the token.
func writeHookJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func hookShort(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// allowHookEvent counts accepted notices for one community over the last hour.
func (s *Server) allowHookEvent(cid string, now time.Time) bool {
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	if s.hookOK == nil {
		s.hookOK = map[string][]time.Time{}
	}
	if kept, exists := s.hookOK[cid]; exists {
		kept = pruneTimes(kept, now.Add(-time.Hour))
		if len(kept) >= hookRatePerHour {
			s.hookOK[cid] = kept
			return false
		}
		s.hookOK[cid] = append(kept, now)
		return true
	}
	pruneTimeEntries(s.hookOK, now.Add(-time.Hour))
	if len(s.hookOK) >= maxHookOKEntries {
		return false
	}
	s.hookOK[cid] = []time.Time{now}
	return true
}

// noteHookMiss records a bad token from this address.
// It returns false when the address is already over the miss budget.
func (s *Server) noteHookMiss(ip string, now time.Time) bool {
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	if s.hookFail == nil {
		s.hookFail = map[string][]time.Time{}
	}
	if kept, exists := s.hookFail[ip]; exists {
		kept = pruneTimes(kept, now.Add(-time.Minute))
		if len(kept) >= hookFailPerMin {
			s.hookFail[ip] = kept
			return false
		}
		s.hookFail[ip] = append(kept, now)
		return true
	}
	pruneTimeEntries(s.hookFail, now.Add(-time.Minute))
	if len(s.hookFail) >= hookFailMapMax {
		return false
	}
	s.hookFail[ip] = []time.Time{now}
	return true
}

// pruneTimes keeps stamps strictly after cut.
func pruneTimes(in []time.Time, cut time.Time) []time.Time {
	kept := in[:0]
	for _, ts := range in {
		if ts.After(cut) {
			kept = append(kept, ts)
		}
	}
	return kept
}

// pruneTimeEntries removes only expired timestamp entries and drops empty
// keys. The caller holds hookMu; live counters are never reset to make room.
func pruneTimeEntries(entries map[string][]time.Time, cut time.Time) {
	for key, stamps := range entries {
		kept := pruneTimes(stamps, cut)
		if len(kept) == 0 {
			delete(entries, key)
			continue
		}
		entries[key] = kept
	}
}

// hookIgnored reports a JSON object this server chooses not to queue,
// so the forge does not retry the delivery.
func hookIgnored(raw []byte) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return false
	}
	if rawText, ok := obj["text"]; ok {
		var s string
		if json.Unmarshal(rawText, &s) == nil {
			return false
		}
	}
	return true
}

// hookText turns a forge body into one wall line.
// keep is false when the object is valid JSON but not an event we publish.
// A non-JSON body returns keep false and an empty line; hookIgnored distinguishes that.
func hookText(raw []byte) (line string, keep bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return "", false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return "", false
	}
	if rawText, ok := obj["text"]; ok {
		var s string
		if json.Unmarshal(rawText, &s) != nil {
			return "", false
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return "", false
		}
		return clipRunes(s, hookTextRunes), true
	}
	if rawRun, ok := obj["workflow_run"]; ok {
		var run struct {
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
			HeadBranch string `json:"head_branch"`
			HTMLURL    string `json:"html_url"`
		}
		if json.Unmarshal(rawRun, &run) != nil {
			return "", false
		}
		if !strings.EqualFold(strings.TrimSpace(run.Conclusion), "failure") {
			return "", false
		}
		name := cleanHookName(run.Name)
		if name == "" {
			name = "workflow"
		}
		line = "Échec du workflow " + name
		if branch := cleanHookName(run.HeadBranch); branch != "" {
			line += " sur " + branch
		}
		if u := safeHTTPS(run.HTMLURL); u != "" {
			line += " " + u
		}
		return clipRunes(line, hookTextRunes), true
	}
	if rawRel, ok := obj["release"]; ok {
		var action string
		if rawAction, ok := obj["action"]; ok {
			json.Unmarshal(rawAction, &action)
		}
		action = strings.ToLower(strings.TrimSpace(action))
		if action != "published" && action != "created" {
			return "", false
		}
		var rel struct {
			TagName string `json:"tag_name"`
			HTMLURL string `json:"html_url"`
		}
		if json.Unmarshal(rawRel, &rel) != nil {
			return "", false
		}
		tag := cleanHookName(rel.TagName)
		if tag == "" {
			return "", false
		}
		line = "Nouvelle version " + tag
		if u := safeHTTPS(rel.HTMLURL); u != "" {
			line += " " + u
		}
		return clipRunes(line, hookTextRunes), true
	}
	return "", false
}

// cleanHookName drops control characters and keeps a short single line.
func cleanHookName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	return clipRunes(strings.Join(strings.Fields(s), " "), hookNameRunes)
}

// safeHTTPS keeps a short https URL with no spaces and no user info.
func safeHTTPS(u string) string {
	u = strings.TrimSpace(u)
	if len(u) == 0 || len(u) >= hookURLMax || strings.ContainsAny(u, " \t\r\n") {
		return ""
	}
	if !strings.HasPrefix(u, "https://") || strings.Contains(u, "@") {
		return ""
	}
	if strings.TrimPrefix(u, "https://") == "" {
		return ""
	}
	return u
}

// clipRunes shortens s to at most n runes.
func clipRunes(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for k := range s {
		if i == n {
			return s[:k]
		}
		i++
	}
	return s
}
