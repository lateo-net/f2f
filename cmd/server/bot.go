//go:build linux

package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	guides "f2f"
	"f2f/internal/bot"
	"f2f/internal/i18n"
	"f2f/internal/markdown"
	"f2f/internal/protocol"
	"f2f/internal/version"
)

// expertBotConcurrency is how many expert generations may run together.
// A further request waits briefly for a free place. Ollama queues the ones that were admitted.
const expertBotConcurrency = 4

// maxBotMessageRunes bounds one assistant request. The HTTP body cap is larger.
const maxBotMessageRunes = 8192

// botAdmissionCheck rechecks the request's current community admission. A nil
// check is used by the direct helper tests and other non-HTTP callers.
type botAdmissionCheck func() error

// botAdmissionError carries the same reason and status as an admission refusal
// through the bot generation pipeline without writing a response prematurely.
type botAdmissionError struct {
	reason string
	status int
}

// Error returns the admission refusal text.
func (e *botAdmissionError) Error() string {
	return e.reason
}

// botAdmissionChecker returns a closure that rechecks admission immediately
// before a bot read, generation, or response. The community lock protects the
// presence and ban snapshot used by the check.
func (s *Server) botAdmissionChecker(cid, peerID string) botAdmissionCheck {
	return func() error {
		c := s.existingCommunity(cid)
		if c == nil {
			return &botAdmissionError{reason: "not a member", status: http.StatusForbidden}
		}
		c.mu.RLock()
		defer c.mu.RUnlock()
		if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
			return &botAdmissionError{reason: reason, status: status}
		}
		return nil
	}
}

// checkBotAdmission runs an optional admission recheck.
func checkBotAdmission(check botAdmissionCheck) error {
	if check == nil {
		return nil
	}
	return check()
}

// botContextError returns a request cancellation error, or nil for a nil or
// live context. Nil contexts retain the connector's background behavior.
func botContextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

// writeBotAdmissionError writes an admission error and reports whether err was
// one. Other generation errors retain their existing handling.
func writeBotAdmissionError(w http.ResponseWriter, err error) bool {
	var admissionErr *botAdmissionError
	if !errors.As(err, &admissionErr) {
		return false
	}
	http.Error(w, admissionErr.reason, admissionErr.status)
	return true
}

// botSlotChan returns the shared standard-generation cap.
// Tests that build a Server without NewServer get a lazy channel of two places.
func (s *Server) botSlotChan() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.botSlots == nil {
		s.botSlots = make(chan struct{}, 2)
	}
	return s.botSlots
}

// takeBotSlot waits up to 30 seconds for one standard-generation place.
// A full cap answers 429. The caller must call releaseBotSlot after the model returns.
func (s *Server) takeBotSlot(w http.ResponseWriter, r *http.Request) bool {
	slots := s.botSlotChan()
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	select {
	case slots <- struct{}{}:
		return true
	case <-timer.C:
		http.Error(w, "bot busy; retry shortly", http.StatusTooManyRequests)
		return false
	case <-r.Context().Done():
		return false
	}
}

// releaseBotSlot frees one standard-generation place taken by takeBotSlot.
func (s *Server) releaseBotSlot() {
	slots := s.botSlotChan()
	select {
	case <-slots:
	default:
	}
}

// handleBot answers one signed assistant request.
func (s *Server) handleBot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		Message     string `json:"message"`
		Language    string `json:"language,omitempty"` // unsigned; selects the /help text
		Profile     string `json:"profile,omitempty"`  // default or the configured expert profile
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if err := decodeCappedJSON(r, 64<<10, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if utf8.RuneCountInString(req.Message) > maxBotMessageRunes {
		http.Error(w, "message too long", http.StatusRequestEntityTooLarge)
		return
	}
	pubBytes, err := base64.StdEncoding.DecodeString(req.PublicKey)
	if err != nil {
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	pub := ed25519.PublicKey(pubBytes)
	sig, err := base64.StdEncoding.DecodeString(req.Signature)
	if err != nil {
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	if !signedPeer(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Message), sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	profile := req.Profile
	if profile == "" {
		profile = "default"
	}
	if profile != "default" && profile != "expert" {
		http.Error(w, "unknown model profile", http.StatusBadRequest)
		return
	}
	if botSlashCommand(req.Message) {
		profile = "default"
	}
	if !s.admit(w, s.existingCommunity(req.CommunityID), req.PeerID) {
		return
	}
	if profile == "expert" {
		if s.ollamaExpert == nil || !s.ollamaExpert.Enabled() {
			http.Error(w, "expert model is not configured", http.StatusForbidden)
			return
		}
		if !s.allowNamed(&s.expertBotLimit, req.PeerID, 1.0/4.0, 1) {
			http.Error(w, "expert model rate limit", http.StatusTooManyRequests)
			return
		}
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		select {
		case s.expertBotSlots <- struct{}{}:
			defer func() { <-s.expertBotSlots }()
		case <-timer.C:
			http.Error(w, "expert model busy", http.StatusTooManyRequests)
			return
		case <-r.Context().Done():
			return
		}
	}
	if profile == "default" && !botSlashCommand(req.Message) && s.ollama.Enabled() {
		if !s.allowNamed(&s.botGenerationLimit, req.PeerID, 1.0/5.0, 1) {
			http.Error(w, "bot rate limit; retry in a few seconds", http.StatusTooManyRequests)
			return
		}
		slots := s.botSlotChan()
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-timer.C:
			http.Error(w, "bot busy; retry shortly", http.StatusTooManyRequests)
			return
		case <-r.Context().Done():
			return
		}
	}
	// Clear the failure counter only after admission, profile, and rate-limit
	// checks have all accepted the request.
	s.clearFailures(clientIP(r), req.CommunityID)
	if strings.Contains(r.Header.Get("Accept"), "application/x-ndjson") && !botSlashCommand(req.Message) {
		s.streamBotReply(w, r.Context(), req.CommunityID, req.PeerID, req.Message, botLanguage(req.Language), profile)
		return
	}
	check := s.botAdmissionChecker(req.CommunityID, req.PeerID)
	reply, err := s.handleBotMessageProfileStreamWithAdmission(r.Context(), req.CommunityID, req.PeerID, req.Message, botLanguage(req.Language), profile, nil, check)
	if err != nil {
		// A cancelled request or a revoked admission has no response to send.
		// Admission failures are written with their normal HTTP status.
		writeBotAdmissionError(w, err)
		return
	}
	if err := r.Context().Err(); err != nil {
		return
	}
	if err := checkBotAdmission(check); err != nil {
		writeBotAdmissionError(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"reply": reply,
		"bot":   "f2f-assistant",
	})
}

// streamBotReply sends generated text fragments as newline-delimited JSON events.
func (s *Server) streamBotReply(w http.ResponseWriter, ctx context.Context, cid, peerID, message, lang, profile string) {
	check := s.botAdmissionChecker(cid, peerID)
	if err := botContextError(ctx); err != nil {
		return
	}
	if err := checkBotAdmission(check); err != nil {
		writeBotAdmissionError(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, canFlush := w.(http.Flusher)
	encoder := json.NewEncoder(w)
	var emitted strings.Builder
	writeChunk := func(chunk string) error {
		if err := encoder.Encode(map[string]string{"chunk": chunk}); err != nil {
			return err
		}
		emitted.WriteString(chunk)
		if canFlush {
			flusher.Flush()
		}
		return nil
	}
	writeChunkAdmitted := func(chunk string) error {
		if err := botContextError(ctx); err != nil {
			return err
		}
		if err := checkBotAdmission(check); err != nil {
			return err
		}
		return writeChunk(chunk)
	}
	reply, err := s.handleBotMessageProfileStreamWithAdmission(ctx, cid, peerID, message, lang, profile, writeChunk, check)
	if err != nil {
		return
	}
	if !strings.HasPrefix(reply, emitted.String()) {
		// A nonstreaming fallback is sent as one final text fragment, but only
		// while this peer is still admitted and the request is still live.
		if err := writeChunkAdmitted(reply); err != nil {
			return
		}
	} else if len(reply) > emitted.Len() {
		if err := writeChunkAdmitted(reply[emitted.Len():]); err != nil {
			return
		}
	}
	if err := botContextError(ctx); err != nil {
		return
	}
	if err := checkBotAdmission(check); err != nil {
		return
	}
	_ = encoder.Encode(map[string]bool{"done": true})
	if canFlush {
		flusher.Flush()
	}
}

// botSlashCommand reports commands that never need an LLM model selection.
func botSlashCommand(message string) bool {
	lower := strings.ToLower(strings.TrimSpace(message))
	return lower == "/help" || lower == "help" || lower == "/peers" ||
		lower == "/status" || lower == "/info" || strings.HasPrefix(lower, "/info ") ||
		lower == "/claim" || strings.HasPrefix(lower, "/claim ") || lower == "/diag" || lower == "/clear"
}

// handleBotMessage answers a signed bot message.
// lang selects the /help text (fr_FR or en_US). The other replies stay in French.
func (s *Server) handleBotMessage(cid, peerID, msg, lang string) string {
	return s.handleBotMessageProfile(cid, peerID, msg, lang, "default")
}

// handleBotMessageProfile answers with a server-selected model profile.
func (s *Server) handleBotMessageProfile(cid, peerID, msg, lang, profile string) string {
	// Direct helpers keep the original background, non-streaming model path.
	// HTTP callers use the context-aware checked variant below.
	reply, _ := s.handleBotMessageProfileStream(nil, cid, peerID, msg, lang, profile, nil)
	return reply
}

// handleBotMessageProfileStream generates a reply and emits model fragments when requested.
// The direct-helper form has no HTTP admission check; the HTTP path uses the
// checked variant so existing slash-command helpers retain their behavior.
func (s *Server) handleBotMessageProfileStream(ctx context.Context, cid, peerID, msg, lang, profile string, onChunk func(string) error) (string, error) {
	return s.handleBotMessageProfileStreamWithAdmission(ctx, cid, peerID, msg, lang, profile, onChunk, nil)
}

// handleBotMessageProfileStreamWithAdmission generates a reply while checking
// admission before sensitive command reads, before each streamed chunk, and
// before the final reply is returned. The defer also covers fallbacks and
// command replies that do not pass through onChunk.
func (s *Server) handleBotMessageProfileStreamWithAdmission(ctx context.Context, cid, peerID, msg, lang, profile string, onChunk func(string) error, check botAdmissionCheck) (reply string, err error) {
	if err := botContextError(ctx); err != nil {
		return "", err
	}
	if err := checkBotAdmission(check); err != nil {
		return "", err
	}
	defer func() {
		if contextErr := botContextError(ctx); contextErr != nil {
			reply = ""
			err = contextErr
			return
		}
		if admissionErr := checkBotAdmission(check); admissionErr != nil {
			reply = ""
			err = admissionErr
		}
	}()
	if onChunk != nil {
		original := onChunk
		onChunk = func(chunk string) error {
			if err := botContextError(ctx); err != nil {
				return err
			}
			if err := checkBotAdmission(check); err != nil {
				return err
			}
			return original(chunk)
		}
	}

	msg = strings.TrimSpace(msg)
	lower := strings.ToLower(msg)

	// Slash commands (always available, no Ollama needed)
	switch {
	case lower == "/help" || lower == "help":
		return i18n.T(lang, "bot_help"), nil
	case lower == "/peers":
		if err := checkBotAdmission(check); err != nil {
			return "", err
		}
		return s.botPeers(cid), nil
	case lower == "/status":
		if err := checkBotAdmission(check); err != nil {
			return "", err
		}
		return s.botStatus(cid, peerID), nil
	case lower == "/info" || strings.HasPrefix(lower, "/info "):
		if err := checkBotAdmission(check); err != nil {
			return "", err
		}
		return s.botInfo(cid, peerID, lower), nil
	case lower == "/claim" || strings.HasPrefix(lower, "/claim "):
		if err := checkBotAdmission(check); err != nil {
			return "", err
		}
		return s.botClaim(cid, peerID), nil
	case lower == "/diag":
		if err := checkBotAdmission(check); err != nil {
			return "", err
		}
		return s.botDiag(cid, peerID), nil
	case lower == "/clear":
		if err := checkBotAdmission(check); err != nil {
			return "", err
		}
		// Drops this peer's recent turns, which are the context the next prompt would send.
		// The chat window itself stays on the client. Other peers are untouched.
		s.forgetAssistantContext(cid, peerID)
		return "", nil
	}

	if err := checkBotAdmission(check); err != nil {
		return "", err
	}
	// Conversation memory. The copy is this call's context even if /clear lands later.
	hist, epoch := s.rememberUserTurn(cid, peerID, msg)
	if err := checkBotAdmission(check); err != nil {
		return "", err
	}

	// Try Ollama if configured. A /clear during the call must not put these turns back.
	if s.ollama.Enabled() {
		var reply string
		var err error
		if onChunk == nil {
			if ctx != nil {
				reply, err = s.callOllamaContext(ctx, cid, peerID, msg, hist, profile)
			} else {
				reply, err = s.callOllama(cid, peerID, msg, hist, profile)
			}
		} else {
			reply, err = s.callOllamaStream(ctx, cid, peerID, msg, hist, profile, onChunk)
		}
		if ctx != nil && botContextError(ctx) != nil {
			return "", botContextError(ctx)
		}
		if err == nil {
			notice := s.takeBotNotice(cid, peerID)
			// A prompt that cannot fit is answered with the warning itself.
			// That warning is not stored as a model turn.
			if notice != "" && reply == notice {
				return notice, nil
			}
			s.keepBotReply(cid, peerID, reply, epoch)
			if notice != "" {
				reply = reply + "\n\n" + notice
			}
			return reply, nil
		}
		if reply != "" && onChunk != nil {
			suffix := "\n\n[La génération a été interrompue ; cette réponse est incomplète.]"
			if emitErr := onChunk(suffix); emitErr != nil {
				return "", emitErr
			}
			reply += suffix
			s.keepBotReply(cid, peerID, reply, epoch)
			return reply, nil
		}
		if profile == "expert" {
			return "Le modèle expert n'a pas répondu. Réessaie plus tard ou choisis le modèle standard.", nil
		}
	}

	// Without a working Ollama call there is no free-form answer, only the commands above.
	return "Je suis l'assistant f2f (mode basique, Ollama non disponible). Utilise /help pour les commandes.", nil
}

// botStateKey scopes assistant history and notifications to one community and
// one peer. Community and peer identifiers cannot contain the NUL separator.
func botStateKey(cid, peerID string) string {
	return cid + "\x00" + peerID
}

// forgetAssistantContext drops one peer's recent assistant turns in one
// community. That text is the context pasted into the next prompt when the
// model is connected. The epoch moves forward so a reply already being
// generated cannot write the turns back. Other peers and communities stay as
// they are; the message is not logged.
func (s *Server) forgetAssistantContext(cid, peerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := botStateKey(cid, peerID)
	delete(s.botMemory, key)
	delete(s.botNotice, key)
	if s.botEpoch == nil {
		s.botEpoch = map[string]uint64{}
	}
	s.botEpoch[key]++
}

// rememberUserTurn stores this peer's line in one community and reports the
// context generation. The history is a copy capped at ten lines, so a later
// /clear cannot change this call's prompt.
func (s *Server) rememberUserTurn(cid, peerID, msg string) (hist []string, epoch uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.botMemory == nil {
		s.botMemory = map[string][]string{}
	}
	if s.botEpoch == nil {
		s.botEpoch = map[string]uint64{}
	}
	key := botStateKey(cid, peerID)
	epoch = s.botEpoch[key]
	prev := s.botMemory[key]
	hist = make([]string, len(prev), len(prev)+1)
	copy(hist, prev)
	hist = append(hist, "User: "+msg)
	if len(hist) > 10 {
		hist = hist[len(hist)-10:]
	}
	s.botMemory[key] = append([]string(nil), hist...)
	return hist, epoch
}

// keepBotReply appends the model line in one community only when /clear has
// not run since epoch. A cleared context stays empty. The reply text is not logged.
func (s *Server) keepBotReply(cid, peerID, reply string, epoch uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := botStateKey(cid, peerID)
	if s.botEpoch[key] != epoch {
		return false
	}
	if s.botMemory == nil {
		s.botMemory = map[string][]string{}
	}
	s.botMemory[key] = append(s.botMemory[key], "Bot: "+reply)
	return true
}

// botStatus groups server resources, SMART health, creator-only RAM and SMART
// details, the inference connector, and service health in one Markdown table.
// Paths, device names, serial numbers, and raw errors stay out: they would map the machine.
func (s *Server) botStatus(cid, peerID string) string {
	rows := [][]string{{"Serveur", "OK — " + version.Current()}}
	rows = append(rows, statusRows(s.botResourceUsage())...)
	creator := s.isCreator(cid, peerID)
	if creator {
		rows = append(rows, statusRows(s.botIndexMemory())...)
	}
	rows = append(rows, statusRows(s.smartStatus(creator))...)
	rows = append(rows, statusRows(s.ollamaStatus())...)
	rows = append(rows, statusRows(s.botServiceLine())...)
	return markdown.Table([]string{"Indicateur", "Valeur"}, rows)
}

// capacityLevel is ok, warn, or crit for remaining RAM or disk space.
// warn is under 20% free or under 2 GiB. crit is under 10% free or under 1 GiB.
// Without a total, only the absolute floors apply.
func capacityLevel(free, total int64) string {
	if free < 0 {
		return "ok"
	}
	if total > 0 {
		pct := free * 100 / total
		if pct < 10 || free < 1<<30 {
			return "crit"
		}
		if pct < 20 || free < 2<<30 {
			return "warn"
		}
		return "ok"
	}
	if free < 1<<30 {
		return "crit"
	}
	if free < 2<<30 {
		return "warn"
	}
	return "ok"
}

// loadLevel is ok, warn, or crit for a 1-minute load average.
// warn starts at one point per core. crit starts at two.
func loadLevel(load float64, cpus int) string {
	if cpus < 1 || load < 0 {
		return "ok"
	}
	per := load / float64(cpus)
	if per >= 2 {
		return "crit"
	}
	if per >= 1 {
		return "warn"
	}
	return "ok"
}

// botServiceLine names failed services other than Ollama, which has its own status block.
func (s *Server) botServiceLine() string {
	var down []string
	if s.store != nil && s.store.Ping() != nil {
		down = append(down, "base de données")
	}
	s.mu.RLock()
	fails := s.blockFails
	s.mu.RUnlock()
	if fails > 0 {
		down = append(down, "listes de blocage")
	}
	if len(down) == 0 {
		return "Services : aucun échec."
	}
	return "Services en échec : " + strings.Join(down, ", ") + "."
}

// botLanguage keeps a known UI locale. A missing, unknown, or oversized value
// falls back to French inside i18n.T. The field is not part of the signature.
func botLanguage(lang string) string {
	lang = strings.TrimSpace(lang)
	if len(lang) > 16 {
		return ""
	}
	switch lang {
	case "fr_FR", "en_US":
		return lang
	default:
		return ""
	}
}

// isCreator reports whether peerID is the persisted creator of this community.
// SQLite is the reference when available; the in-memory value is only a
// fallback for servers constructed without a store (for example, small tests).
func (s *Server) isCreator(cid, peerID string) bool {
	if peerID == "" || cid == "" {
		return false
	}
	if s.store != nil {
		stored, err := s.store.GetCreator(cid)
		return err == nil && stored != "" && stored == peerID
	}
	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if !ok {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.creator != "" && c.creator == peerID
}

// indexPersistHint tells the creator how the admin can move indexes out of RAM.
const indexPersistHint = " L'administrateur peut activer les index permanents (persist_indexes: true) et redémarrer le serveur : ils restent sur disque et libèrent la mémoire vive."

// formatRAM renders a byte count for a chat reply.
func formatRAM(n int64) string {
	if n < 0 {
		n = 0
	}
	const (
		ki = 1024
		mi = 1024 * ki
		gi = 1024 * mi
	)
	switch {
	case n >= gi:
		return fmt.Sprintf("%.1f Gio", float64(n)/float64(gi))
	case n >= mi:
		return fmt.Sprintf("%.1f Mio", float64(n)/float64(mi))
	case n >= ki:
		return fmt.Sprintf("%.1f Kio", float64(n)/float64(ki))
	default:
		return fmt.Sprintf("%d octets", n)
	}
}

// botIndexMemory adds the moderator-only available RAM and the file-index footprint.
// Near the index budget, and only while indexes are still kept in memory,
// it adds the permanent-index reminder.
func (s *Server) botIndexMemory() string {
	level, pct, indexUsed, _ := s.indexUse()
	total := readTotalRAM()
	avail := readAvailableRAM()
	var b strings.Builder
	switch {
	case total > 0 && avail >= 0 && total >= avail:
		fmt.Fprintf(&b, "Mémoire vive disponible : %s", formatRAM(avail))
	case avail >= 0:
		fmt.Fprintf(&b, "Mémoire vive disponible : %s", formatRAM(avail))
	default:
		b.WriteString("Mémoire vive disponible : quantité inconnue.")
	}
	if indexUsed > 0 {
		fmt.Fprintf(&b, "\nIndex de fichiers : %s en mémoire", formatRAM(indexUsed))
		if total > avail {
			machineUsed := total - avail
			if machineUsed > 0 {
				fmt.Fprintf(&b, " (%d %% de la mémoire utilisée)", int(indexUsed*100/machineUsed))
			}
		}
		b.WriteString(".")
		switch level {
		case "full":
			fmt.Fprintf(&b, " Limite atteinte (%d %%). Les nouveaux envois sont refusés.", pct)
		case "high":
			fmt.Fprintf(&b, " On s'approche de la limite (%d %%).", pct)
		}
		if !s.persistIndexes && (level == "high" || level == "full") {
			b.WriteString(indexPersistHint)
		}
	} else if s.persistIndexes {
		b.WriteString("\nIndex de fichiers : sur disque, pas en mémoire vive.")
	} else {
		b.WriteString("\nIndex de fichiers : aucun en mémoire vive.")
	}
	return b.String()
}

// botPeers lists who is online in a Markdown table. Each row adds the version
// that peer announced. An empty version is shown as unknown; the list is not a
// proof of the binary. Received names are sanitized and truncated here too,
// with a visible warning when their original value was non-conforming.
func (s *Server) botPeers(cid string) string {
	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if !ok {
		return "Aucune communauté active ou aucun pair en ligne."
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	now := time.Now().Unix()
	var rows [][]string
	for id, p := range c.peers {
		if p == nil || !peerPresenceCurrent(p, now) {
			continue
		}
		ver := p.Version
		if ver == "" {
			ver = "unknown"
		}
		short := id
		if len(short) > 8 {
			short = short[:8]
		}
		name, conforming := protocol.SanitizeNickname(p.Name)
		if name == "" {
			name = "—"
		}
		if !conforming {
			name += " [Potentiellement hostile]"
		}
		rows = append(rows, []string{
			name,
			short,
			p.Endpoint,
			fmt.Sprintf("il y a %ds", now-p.LastSeen),
			ver,
		})
	}
	if len(rows) == 0 {
		return "Aucun pair en ligne pour le moment."
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i][0] == rows[j][0] {
			return rows[i][1] < rows[j][1]
		}
		return rows[i][0] < rows[j][0]
	})
	return "Pairs en ligne :\n\n" + markdown.Table(
		[]string{"Pseudonyme", "Identifiant", "Endpoint", "Dernière vue", "Version"}, rows,
	)
}

// botDiag describes this peer's presence and how fresh the other heartbeats are.
// A heartbeat older than diagStaleSeconds is counted as late. The client adds
// the measured server latency and the direct or relay links.
func (s *Server) botDiag(cid, peerID string) string {
	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if !ok {
		return "Diagnostic : ta communauté n'a pas encore de présence enregistrée. Vérifie le secret et que le serveur est joignable."
	}
	c.mu.RLock()
	p, exists := c.peers[peerID]
	now := time.Now().Unix()
	fresh, late := 0, 0
	for _, peer := range c.peers {
		if peer.LastSeen <= 0 || now-peer.LastSeen > diagStaleSeconds {
			late++
			continue
		}
		fresh++
	}
	endpoint, lastSeen := "", int64(0)
	if exists && p != nil {
		endpoint, lastSeen = p.Endpoint, p.LastSeen
	} else {
		exists = false
	}
	c.mu.RUnlock()
	if !exists {
		return "Diagnostic : tu n'apparais pas dans la liste des pairs. Le heartbeat fonctionne-t-il ? Vérifie l'URL du serveur et le secret de communauté."
	}
	age := now - lastSeen
	if lastSeen <= 0 {
		age = -1
	}
	rows := [][]string{{"Présence", fmt.Sprintf("Tu es enregistré (%s)", endpoint)}}
	if age < 0 {
		rows = append(rows, []string{"Dernier signal", "instant inconnu"})
	} else {
		rows = append(rows, []string{"Dernier signal", fmt.Sprintf("il y a %d s", age)})
		if age > diagStaleSeconds {
			rows = append(rows, []string{"Avertissement", "Ce signal est en retard par rapport au rythme habituel (environ 4 s)"})
		}
	}
	rows = append(rows, []string{"Présences", fmt.Sprintf("%d récente(s), %d en retard (plus de %d s)", fresh, late, diagStaleSeconds)})
	return "Diagnostic\n\n" + markdown.Table([]string{"Indicateur", "Valeur"}, rows)
}

// diagStaleSeconds is how long a heartbeat may sit before /diag calls it late.
const diagStaleSeconds int64 = 16

// callOllama asks the configured model for one reply using the legacy
// background, non-streaming connector path used by direct helpers.
func (s *Server) callOllama(cid, peerID, msg string, hist []string, profile string) (string, error) {
	return s.askAssistant(nil, cid, peerID, msg, hist, profile, nil)
}

// callOllamaContext asks for one reply with the HTTP request's context. The
// connector's non-streaming API has no context parameter, so the request path
// uses its context-aware streaming API with a nil chunk callback.
func (s *Server) callOllamaContext(ctx context.Context, cid, peerID, msg string, hist []string, profile string) (string, error) {
	return s.askAssistant(ctx, cid, peerID, msg, hist, profile, nil)
}

// callOllamaStream sends a contextual prompt to the selected model and relays its fragments.
func (s *Server) callOllamaStream(ctx context.Context, cid, peerID, msg string, hist []string, profile string, onChunk func(string) error) (string, error) {
	return s.askAssistant(ctx, cid, peerID, msg, hist, profile, onChunk)
}

// askAssistant fits the prompt to the window loaded by the compatible endpoint, then generates one reply.
// The notice for a reduced context is stored apart from the model text, so the next
// turn does not treat that warning as something the model said.
func (s *Server) askAssistant(ctx context.Context, cid, peerID, msg string, hist []string, profile string, onChunk func(string) error) (string, error) {
	short := cid
	if len(short) > 8 {
		short = short[:8]
	}
	// The sections are chosen here, next to the model call, and sent whole.
	// A client cannot substitute another text. Only the member guides are
	// eligible, plus the moderator guide when this peer moderates the community.
	parts := bot.PromptParts{
		Community:     short,
		History:       append([]string(nil), hist...),
		UserMsg:       msg,
		Documentation: guides.Excerpt(msg, s.isCreator(cid, peerID)),
		Expert:        profile == "expert",
	}
	model := s.ollama
	if profile == "expert" {
		model = s.ollamaExpert
	}
	if model == nil || !model.Enabled() {
		return "", fmt.Errorf("requested model profile is unavailable")
	}
	window := model.LoadedContext()
	fitted, ok := bot.FitPrompt(parts, window)
	if !ok {
		s.setBotNotice(cid, peerID, bot.ContextNotice(fitted, false, true))
		return bot.ContextNotice(fitted, false, true), nil
	}
	gen, err := s.generateAssistant(ctx, model, profile, fitted.Parts.Render(), onChunk)
	if errors.Is(err, bot.ErrContextExceeded) {
		window = model.LoadedContext()
		if window > 0 {
			fitted, ok = bot.FitPrompt(parts, window)
		} else {
			fitted = bot.ForceCompact(parts)
			ok = true
		}
		if !ok {
			notice := bot.ContextNotice(fitted, false, true)
			s.setBotNotice(cid, peerID, notice)
			return notice, nil
		}
		log.Printf("bot prompt compacted after context refusal")
		gen, err = s.generateAssistant(ctx, model, profile, fitted.Parts.Render(), onChunk)
		if errors.Is(err, bot.ErrContextExceeded) {
			fitted = bot.ForceCompact(fitted.Parts)
			gen, err = s.generateAssistant(ctx, model, profile, fitted.Parts.Render(), onChunk)
		}
		if errors.Is(err, bot.ErrContextExceeded) {
			notice := bot.ContextNotice(fitted, false, true)
			s.setBotNotice(cid, peerID, notice)
			return notice, nil
		}
	}
	if err != nil {
		return gen.Text, err
	}
	if window <= 0 {
		window = model.LoadedContext()
	}
	notice := bot.ContextNotice(fitted, gen.Cut(window), false)
	if notice != "" {
		log.Printf("bot context notice: history_dropped=%t docs_shortened=%t reply_cut=%t window=%d", fitted.DroppedHistory, fitted.ShortenedDocs, gen.Cut(window), window)
	}
	s.setBotNotice(cid, peerID, notice)
	return gen.Text, nil
}

// generateAssistant sends one fitted prompt to the standard or expert connector.
func (s *Server) generateAssistant(ctx context.Context, model *bot.Connector, profile, prompt string, onChunk func(string) error) (bot.Generation, error) {
	if onChunk == nil {
		if ctx != nil {
			// There is no context-aware non-streaming connector method. A nil
			// callback gives the same complete generation while honoring ctx.
			if profile == "expert" {
				return model.GenerateLongStreamReply(ctx, prompt, nil)
			}
			return model.GenerateStreamReply(ctx, prompt, nil)
		}
		if profile == "expert" {
			return model.GenerateLongReply(prompt)
		}
		return model.GenerateReply(prompt)
	}
	if profile == "expert" {
		return model.GenerateLongStreamReply(ctx, prompt, onChunk)
	}
	return model.GenerateStreamReply(ctx, prompt, onChunk)
}

// setBotNotice stores the context warning for the reply about to be returned
// in one community.
func (s *Server) setBotNotice(cid, peerID, notice string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.botNotice == nil {
		s.botNotice = map[string]string{}
	}
	key := botStateKey(cid, peerID)
	if notice == "" {
		delete(s.botNotice, key)
		return
	}
	s.botNotice[key] = notice
}

// takeBotNotice returns and clears the context warning for this peer and
// community.
func (s *Server) takeBotNotice(cid, peerID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := botStateKey(cid, peerID)
	notice := s.botNotice[key]
	delete(s.botNotice, key)
	return notice
}
