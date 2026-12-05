package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"f2f/internal/blocklist"
	"f2f/internal/bot"
	"f2f/internal/protocol"
	"f2f/internal/storage"
	"f2f/internal/templates"
	"golang.org/x/time/rate"
)

type PeerInfo struct {
	PeerID     string `json:"peer_id"`
	Endpoint   string `json:"endpoint"`
	PublicKey  string `json:"public_key"` // base64
	LastSeen   int64  `json:"last_seen"`
	pub        ed25519.PublicKey
}

type Community struct {
	mu      sync.RWMutex
	peers   map[string]*PeerInfo
	signals map[string][]SignalMsg
	creator string
	banned  map[string]bool
	silenced map[string]int64 // peerID -> unix until (0 = permanent)
	indexes map[string][]byte
	indexTS map[string]int64
	wall    []byte
}

type lockout struct {
	failures int
	until    time.Time
	level    int // escalation level
}

// Server is the centralized discovery and signaling node.
// It never sees community secrets or cleartext file indexes.
// Presence is in-memory; creator and bans are persisted in SQLite.
type Server struct {
	mu          sync.RWMutex
	communities map[string]*Community
	ollama      *bot.Connector
	botMemory   map[string][]string
	store       *storage.Store
	metrics     *storage.MetricsStore
	modLevel    string
	bl          *blocklist.List
	lockouts    map[string]*lockout
	ipLimiter   map[string]*rate.Limiter
	peerScore   map[string]int
	createCount map[string][]int64
	maxCreates  int
	allowCreate    bool
	persistIndexes bool
}

// NewServer creates a server with the given configuration.
// allowPrivate controls whether RFC1918 ranges are blocked (false = block them).
func NewServer(ollamaURL, ollamaModel, dbPath, modLevel, blockFile string, extraLists []string, autoLevel1 bool, allowCreate bool, allowPrivate bool, persistIndexes bool) *Server {
	store, err := storage.Open(dbPath)
	if err != nil {
		log.Fatalf("sqlite: %v", err)
	}
	if modLevel == "" {
		modLevel = store.GetSetting("mod_level", "off")
	}
	metrics, _ := storage.OpenMetrics(dbPath + ".metrics")
	s := &Server{
		communities: make(map[string]*Community),
		ollama:      bot.New(ollamaURL, ollamaModel),
		botMemory:   make(map[string][]string),
		store:       store,
		metrics:     metrics,
		modLevel:    modLevel,
		lockouts:    make(map[string]*lockout),
		allowCreate:    allowCreate,
		persistIndexes: persistIndexes,
	}
	s.reloadBlocklists(blockFile, extraLists, autoLevel1, allowPrivate)
	go s.cleanup()
	go s.purgeMetrics()
	if s.ollama.Enabled() {
		go s.monitorLoop()
	}
	return s
}

func systemSnapshot() string {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return fmt.Sprintf("goroutines=%d alloc=%dMB sys=%dMB gc=%d",
		runtime.NumGoroutine(),
		m.Alloc/1024/1024,
		m.Sys/1024/1024,
		m.NumGC)
}

// monitorLoop periodically records metrics and asks the LLM (if enabled)
// to assess whether recent auth failures indicate an attack.
func (s *Server) monitorLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.mu.RLock()
		var summary []string
		total := 0
		communities := len(s.communities)
		peers := 0
		for _, c := range s.communities {
			c.mu.RLock()
			peers += len(c.peers)
			c.mu.RUnlock()
		}
		for key, lo := range s.lockouts {
			if lo.failures > 0 {
				summary = append(summary, fmt.Sprintf("%s: %d failures (level %d)", key, lo.failures, lo.level))
				total += lo.failures
			}
		}
		s.mu.RUnlock()

		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		s.metrics.Record(communities, peers, total, runtime.NumGoroutine(), int(m.Alloc/1024/1024), "")

		if total == 0 {
			s.store.SetSetting("last_alert", "")
			continue
		}

		log.Printf("client auth anomalies: %d total failures", total)

		if !s.ollama.Enabled() {
			if total > 50 {
				s.store.SetSetting("last_alert", fmt.Sprintf("High auth failure rate: %d", total))
			}
			continue
		}

		// fetch history for context
		recent, _ := s.metrics.Recent(12) // last hour
		anomalies, _ := s.metrics.Anomalies(24, 5)
		var hist []string
		for _, r := range recent {
			hist = append(hist, fmt.Sprintf("ts=%v fails=%v peers=%v", r["ts"], r["auth_failures"], r["peers"]))
		}
		var anom []string
		for _, a := range anomalies {
			anom = append(anom, fmt.Sprintf("ts=%v fails=%v", a["ts"], a["auth_failures"]))
		}

		prompt := fmt.Sprintf(`Tu es un analyste sécurité pour un serveur f2f.
État actuel : communautés=%d pairs=%d échecs=%d goroutines=%d
Échecs en cours :
%s

Historique récent (échantillons) :
%s

Anomalies des dernières 24h :
%s

En t'appuyant sur l'évolution historique, y a-t-il une tendance anormale ou une attaque ?
Réponds uniquement par : OK, SUSPECT ou ATTAQUE
Puis une phrase courte.`, communities, peers, total, runtime.NumGoroutine(),
			strings.Join(summary, "\n"), strings.Join(hist, "\n"), strings.Join(anom, "\n"))

		if reply, err := s.ollama.Generate(prompt); err == nil {
			upper := strings.ToUpper(reply)
			if strings.Contains(upper, "ATTAQUE") || strings.Contains(upper, "SUSPECT") {
				log.Printf("BOT ALERT: %s", reply)
				s.store.SetSetting("last_alert", reply)
			} else {
				s.store.SetSetting("last_alert", "")
			}
		}
	}
}

// reloadBlocklists rebuilds the active blocklist from embedded bogons,
// local files, and optional remote lists.
func (s *Server) reloadBlocklists(localFile string, extra []string, autoLevel1 bool, allowPrivate bool) {
	var lists []*blocklist.List

	// Always include embedded bogons (private ranges optional)
	lists = append(lists, blocklist.EmbeddedBogons(allowPrivate))

	if localFile != "" {
		if l, err := blocklist.LoadFile(localFile); err == nil {
			lists = append(lists, l)
			log.Printf("loaded local blocklist %s", localFile)
		} else {
			log.Printf("local blocklist %s: %v", localFile, err)
		}
	}

	if autoLevel1 {
		log.Println("trying Bluetack Level1 (optional)...")
		if l, err := blocklist.Download(blocklist.BluetackLevel1); err == nil {
			lists = append(lists, l)
			log.Println("Bluetack Level1 loaded")
		} else {
			log.Printf("Bluetack Level1 skipped: %v", err)
		}
	}

	for _, u := range extra {
		if l, err := blocklist.Download(u); err == nil {
			lists = append(lists, l)
			log.Printf("loaded extra blocklist %s", u)
		} else {
			log.Printf("extra blocklist %s: %v", u, err)
		}
	}

	s.mu.Lock()
	s.bl = blocklist.Merge(lists...)
	s.mu.Unlock()
}

func (s *Server) getOrCreate(cid string) *Community {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.communities[cid]
	if !ok {
		creator, _ := s.store.GetCreator(cid)
		bans, _ := s.store.LoadBans(cid)
		c = &Community{
			peers:    make(map[string]*PeerInfo),
			signals:  make(map[string][]SignalMsg),
			creator:  creator,
			banned:   bans,
			silenced: make(map[string]int64),
			indexes:  make(map[string][]byte),
			indexTS:  make(map[string]int64),
		}
		if s.persistIndexes {
			if loaded, err := s.store.LoadFileIndexes(cid); err == nil {
				c.indexes = loaded
			}
		}
		s.communities[cid] = c
	}
	return c
}

// checkLockout reports whether the IP+community is currently locked out.
func (s *Server) checkLockout(ip, cid string) (blocked bool, retryAfter time.Duration) {
	key := ip + "|" + cid
	s.mu.RLock()
	lo, ok := s.lockouts[key]
	s.mu.RUnlock()
	if !ok {
		return false, 0
	}
	if time.Now().Before(lo.until) {
		return true, time.Until(lo.until)
	}
	return false, 0
}

func (s *Server) recordFailure(ip, cid string) {
	key := ip + "|" + cid
	s.mu.Lock()
	defer s.mu.Unlock()
	lo, ok := s.lockouts[key]
	if !ok {
		lo = &lockout{}
		s.lockouts[key] = lo
	}
	lo.failures++
	log.Printf("client auth failure from %s on community %s (count=%d)", ip, cid[:8], lo.failures)
	if lo.failures >= 10 {
		lo.level++
		lo.failures = 0
		// escalating: 5min, 15min, 1h, 6h, 24h...
		durations := []time.Duration{
			5 * time.Minute,
			15 * time.Minute,
			1 * time.Hour,
			6 * time.Hour,
			24 * time.Hour,
		}
		idx := lo.level - 1
		if idx >= len(durations) {
			idx = len(durations) - 1
		}
		lo.until = time.Now().Add(durations[idx])
		log.Printf("lockout %s community %s level %d for %v", ip, cid[:8], lo.level, durations[idx])
	}
}

// clearFailures resets the failure counter after a successful auth.
func (s *Server) clearFailures(ip, cid string) {
	key := ip + "|" + cid
	s.mu.Lock()
	delete(s.lockouts, key)
	s.mu.Unlock()
}

func (s *Server) cleanupIndexes(ttlHours int) {
	if ttlHours <= 0 {
		ttlHours = 48
	}
	cutoff := time.Now().Unix() - int64(ttlHours*3600)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.communities {
		c.mu.Lock()
		for id, ts := range c.indexTS {
			if ts < cutoff {
				delete(c.indexes, id)
				delete(c.indexTS, id)
			}
		}
		c.mu.Unlock()
	}
}

func (s *Server) purgeMetrics() {
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		// keep 30 days by default
		n, err := s.metrics.PurgeOlderThan(30)
		if err != nil {
			log.Printf("metrics purge: %v", err)
			continue
		}
		if n > 0 {
			log.Printf("purged %d old metrics samples", n)
		}
	}
}

func (s *Server) cleanup() {
	for range time.Tick(30 * time.Second) {
		cutoff := time.Now().Unix() - 90
		s.mu.RLock()
		for _, c := range s.communities {
			c.mu.Lock()
			for id, p := range c.peers {
				if p.LastSeen < cutoff {
					delete(c.peers, id)
				}
			}
			c.mu.Unlock()
		}
		s.mu.RUnlock()
	}
}

type PresenceReq struct {
	CommunityID string `json:"community_id"`
	PeerID      string `json:"peer_id"`
	Endpoint    string `json:"endpoint"`
	PublicKey   string `json:"public_key"`
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
}

func clientIP(r *http.Request) string {
	ip := r.RemoteAddr
	if i := strings.LastIndex(ip, ":"); i > 0 {
		ip = ip[:i]
	}
	return ip
}

func (s *Server) allowIP(ip string) bool {
	s.mu.Lock()
	lim, ok := s.ipLimiter[ip]
	if !ok {
		lim = rate.NewLimiter(rate.Limit(5), 10) // 5 req/s, burst 10
		s.ipLimiter[ip] = lim
	}
	s.mu.Unlock()
	return lim.Allow()
}

func verifyPoW(challenge, nonce string, difficulty int) bool {
	h := sha256.Sum256([]byte(challenge + nonce))
	zeros := 0
	for _, b := range h {
		if b == 0 {
			zeros += 8
			continue
		}
		for i := 7; i >= 0; i-- {
			if b&(1<<uint(i)) == 0 {
				zeros++
			} else {
				return zeros >= difficulty
			}
		}
	}
	return zeros >= difficulty
}

func (s *Server) canCreate(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	dayAgo := now - 86400
	var recent []int64
	for _, ts := range s.createCount[ip] {
		if ts > dayAgo {
			recent = append(recent, ts)
		}
	}
	s.createCount[ip] = recent
	return len(recent) < s.maxCreates
}

func (s *Server) recordCreate(ip string) {
	s.mu.Lock()
	s.createCount[ip] = append(s.createCount[ip], time.Now().Unix())
	s.mu.Unlock()
}

func (s *Server) adjustScore(peerID string, delta int) {
	s.mu.Lock()
	s.peerScore[peerID] += delta
	if s.peerScore[peerID] > 100 {
		s.peerScore[peerID] = 100
	}
	if s.peerScore[peerID] < -100 {
		s.peerScore[peerID] = -100
	}
	s.mu.Unlock()
}

func (s *Server) failAuth(w http.ResponseWriter, r *http.Request, cid string) {
	ip := clientIP(r)
	s.recordFailure(ip, cid)
	s.adjustScore(r.URL.Query().Get("peer_id"), -5)
	http.Error(w, "invalid signature", http.StatusUnauthorized)
}

func (s *Server) checkAuthAllowed(w http.ResponseWriter, r *http.Request, cid string) bool {
	ip := r.RemoteAddr
	if i := strings.LastIndex(ip, ":"); i > 0 {
		ip = ip[:i]
	}
	if blocked, retry := s.checkLockout(ip, cid); blocked {
		w.Header().Set("Retry-After", fmt.Sprintf("%.0f", retry.Seconds()))
		http.Error(w, "too many failures", http.StatusTooManyRequests)
		return false
	}
	return true
}

func (s *Server) handlePresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req PresenceReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}

	pubBytes, err := base64.StdEncoding.DecodeString(req.PublicKey)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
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
	payload := []byte(req.Endpoint + "|" + req.PublicKey)
	if !protocol.Verify(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		s.failAuth(w, r, req.CommunityID)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)

	c := s.getOrCreate(req.CommunityID)
	c.mu.Lock()
	if c.banned[req.PeerID] {
		c.mu.Unlock()
		http.Error(w, "banned", http.StatusForbidden)
		return
	}
	if c.creator == "" {
		c.creator = req.PeerID
		s.store.SetCreator(req.CommunityID, req.PeerID)
		log.Printf("community %s creator set to %s", req.CommunityID[:8], req.PeerID[:8])
	}
	c.peers[req.PeerID] = &PeerInfo{
		PeerID:    req.PeerID,
		Endpoint:  req.Endpoint,
		PublicKey: req.PublicKey,
		LastSeen:  time.Now().Unix(),
		pub:       pub,
	}
	c.mu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePeers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	tsStr := q.Get("timestamp")
	sigB64 := q.Get("signature")
	pubB64 := q.Get("public_key")

	if cid == "" || peerID == "" || tsStr == "" || sigB64 == "" || pubB64 == "" {
		http.Error(w, "missing params", http.StatusBadRequest)
		return
	}

	var ts int64
	fmt.Sscanf(tsStr, "%d", &ts)

	pubBytes, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil {
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	pub := ed25519.PublicKey(pubBytes)

	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}

	if !s.checkAuthAllowed(w, r, cid) {
		return
	}
	if !protocol.Verify(pub, cid, peerID, ts, []byte("list"), sig) {
		s.failAuth(w, r, cid)
		return
	}
	s.clearFailures(clientIP(r), cid)

	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if !ok {
		json.NewEncoder(w).Encode(map[string]any{"peers": []any{}})
		return
	}

	c.mu.RLock()
	var list []*PeerInfo
	for id, p := range c.peers {
		if id != peerID {
			list = append(list, p)
		}
	}
	c.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"peers": list})
}

type SignalReq struct {
	CommunityID string `json:"community_id"`
	From        string `json:"from"`
	To          string `json:"to"`
	Payload     string `json:"payload"` // base64 opaque
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
	PublicKey   string `json:"public_key"`
}

type SignalMsg struct {
	From    string `json:"from"`
	Payload string `json:"payload"`
	TS      int64  `json:"ts"`
}

// simple in-memory signal inbox per community per peer
func (s *Server) handleSignal(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req SignalReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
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
		payload := []byte(req.To + "|" + req.Payload)
		if !protocol.Verify(pub, req.CommunityID, req.From, req.Timestamp, payload, sig) {
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		// Store for recipient
		c := s.getOrCreate(req.CommunityID)
		c.mu.Lock()
		c.signals[req.To] = append(c.signals[req.To], SignalMsg{
			From:    req.From,
			Payload: req.Payload,
			TS:      time.Now().Unix(),
		})
		// keep only last 20
		if len(c.signals[req.To]) > 20 {
			c.signals[req.To] = c.signals[req.To][len(c.signals[req.To])-20:]
		}
		c.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodGet {
		// poll signals for self
		q := r.URL.Query()
		cid := q.Get("community_id")
		peerID := q.Get("peer_id")
		// (signature verification omitted for brevity in this stub; add same as /peers in production)
		s.mu.RLock()
		c, ok := s.communities[cid]
		s.mu.RUnlock()
		if !ok {
			json.NewEncoder(w).Encode([]SignalMsg{})
			return
		}
		c.mu.Lock()
		msgs := c.signals[peerID]
		c.signals[peerID] = nil
		c.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(msgs)
		return
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
}

func (s *Server) handleBot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		Message     string `json:"message"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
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
	if !protocol.Verify(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Message), sig) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	reply := s.handleBotMessage(req.CommunityID, req.PeerID, req.Message)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"reply": reply,
		"bot":   "f2f-assistant",
	})
}

func (s *Server) handleBotMessage(cid, peerID, msg string) string {
	msg = strings.TrimSpace(msg)
	lower := strings.ToLower(msg)

	// Slash commands (always available, no Ollama needed)
	switch {
	case lower == "/help" || lower == "help":
		return `Commandes disponibles :
/help — cette aide
/peers — pairs en ligne dans ta communauté
/status — état du serveur et d'Ollama
/diag — diagnostic de connexion
/files — (côté client) lancer une recherche
Tu peux aussi discuter normalement. Ollama est optionnel.`
	case lower == "/peers":
		return s.botPeers(cid)
	case lower == "/status":
		status := "Serveur OK"
		if !s.ollama.Enabled() {
			status += " | Ollama : désactivé"
		} else {
			status += " | Ollama : " + s.ollama.URL + " (" + s.ollama.Model + ")"
		}
		return status
	case lower == "/diag" || strings.Contains(lower, "connexion") || strings.Contains(lower, "pourquoi"):
		return s.botDiag(cid, peerID)
	}

	// Conversation memory
	s.mu.Lock()
	hist := s.botMemory[peerID]
	hist = append(hist, "User: "+msg)
	if len(hist) > 10 {
		hist = hist[len(hist)-10:]
	}
	s.botMemory[peerID] = hist
	s.mu.Unlock()

	// Try Ollama if configured
	if s.ollama.Enabled() {
		if reply, err := s.callOllama(cid, peerID, msg, hist); err == nil {
			s.mu.Lock()
			s.botMemory[peerID] = append(s.botMemory[peerID], "Bot: "+reply)
			s.mu.Unlock()
			return reply
		}
	}

	// Fallback without Ollama
	return "Je suis l'assistant f2f (mode basique, Ollama non disponible). Utilise /help pour les commandes. Tu peux aussi me poser des questions simples sur l'application."
}

func (s *Server) botPeers(cid string) string {
	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if !ok {
		return "Aucune communauté active ou aucun pair en ligne."
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.peers) == 0 {
		return "Aucun pair en ligne pour le moment."
	}
	var b strings.Builder
	b.WriteString("Pairs en ligne :\n")
	for id, p := range c.peers {
		fmt.Fprintf(&b, "- %s @ %s (vu il y a %ds)\n", id[:8], p.Endpoint, time.Now().Unix()-p.LastSeen)
	}
	return b.String()
}

func (s *Server) botDiag(cid, peerID string) string {
	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if !ok {
		return "Diagnostic : ta communauté n'a pas encore de présence enregistrée. Vérifie le secret et que le serveur est joignable."
	}
	c.mu.RLock()
	p, exists := c.peers[peerID]
	count := len(c.peers)
	c.mu.RUnlock()
	if !exists {
		return "Diagnostic : tu n'apparais pas dans la liste des pairs. Le heartbeat fonctionne-t-il ? Vérifie l'URL du serveur et le secret de communauté."
	}
	return fmt.Sprintf("Diagnostic : tu es bien enregistré (%s). %d pair(s) dans la communauté. Si les connexions directes échouent, le fallback DIAL via signaling devrait aider.", p.Endpoint, count)
}

func (s *Server) callOllama(cid, peerID, msg string, hist []string) (string, error) {
	var history string
	for _, h := range hist {
		history += h + "\n"
	}
	short := cid
	if len(cid) > 8 {
		short = cid[:8]
	}
	prompt := bot.BuildPrompt(short, history, msg)
	return s.ollama.Generate(prompt)
}

func (s *Server) handleMod(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`      // actor
		Target      string `json:"target"`       // peer to kick/ban
		Action      string `json:"action"`       // "kick" or "ban"
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	pubBytes, _ := base64.StdEncoding.DecodeString(req.PublicKey)
	pub := ed25519.PublicKey(pubBytes)
	sig, _ := base64.StdEncoding.DecodeString(req.Signature)
	payload := []byte(req.Action + "|" + req.Target)
	if !protocol.Verify(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	s.mu.RLock()
	c, ok := s.communities[req.CommunityID]
	s.mu.RUnlock()
	if !ok {
		http.Error(w, "no such community", http.StatusNotFound)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.creator != req.PeerID {
		http.Error(w, "not creator", http.StatusForbidden)
		return
	}
	if req.Target == c.creator {
		http.Error(w, "cannot moderate creator", http.StatusBadRequest)
		return
	}
	switch req.Action {
	case "kick":
		delete(c.peers, req.Target)
		log.Printf("kick %s from %s by %s", req.Target[:8], req.CommunityID[:8], req.PeerID[:8])
	case "ban":
		delete(c.peers, req.Target)
		c.banned[req.Target] = true
		s.store.Ban(req.CommunityID, req.Target)
		log.Printf("ban %s from %s by %s", req.Target[:8], req.CommunityID[:8], req.PeerID[:8])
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

func (s *Server) handleRole(w http.ResponseWriter, r *http.Request) {
	// GET /v1/role?community_id=...&peer_id=... (signed)
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	// minimal check
	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	role := "member"
	if ok {
		c.mu.RLock()
		if c.creator == peerID {
			role = "creator"
		}
		c.mu.RUnlock()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"role": role})
}

func modRank(level string) int {
	switch level {
	case "ban":
		return 3
	case "censor":
		return 2
	case "warn":
		return 1
	default:
		return 0
	}
}

func strictest(a, b string) string {
	if modRank(a) >= modRank(b) {
		return a
	}
	return b
}

func (s *Server) handleSetCommunityMod(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		Level       string `json:"level"`
		Prompt      string `json:"prompt"` // custom policy description
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	// verify signature and that caller is creator
	pubBytes, _ := base64.StdEncoding.DecodeString(req.PublicKey)
	pub := ed25519.PublicKey(pubBytes)
	sig, _ := base64.StdEncoding.DecodeString(req.Signature)
	if !protocol.Verify(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Level), sig) {
		s.failAuth(w, r, req.CommunityID)
		return
	}
	c := s.getOrCreate(req.CommunityID)
	c.mu.RLock()
	isCreator := c.creator == req.PeerID
	c.mu.RUnlock()
	if !isCreator {
		http.Error(w, "not creator", http.StatusForbidden)
		return
	}
	s.store.SetSetting("mod_"+req.CommunityID, req.Level)
	if req.Prompt != "" {
		s.store.SetSetting("modprompt_"+req.CommunityID, req.Prompt)
	}
	log.Printf("community %s mod level=%s prompt set by creator", req.CommunityID[:8], req.Level)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleModerateText(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Text        string `json:"text"`
		CommunityID string `json:"community_id"`
	}
	json.NewDecoder(r.Body).Decode(&req)

	cid := req.CommunityID
	commLevel := s.store.GetSetting("mod_"+cid, "off")
	commPrompt := s.store.GetSetting("modprompt_"+cid, "")
	adminPrompt := s.store.GetSetting("mod_prompt", "Is this message appropriate? Answer only YES or NO.")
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

	if s.ollama.Enabled() && modRank(effective) > 0 {
		prompt := fmt.Sprintf("%s\n\nMessage: %s\n\nAnswer only YES or NO.", policyPrompt, req.Text)
		if reply, err := s.ollama.Generate(prompt); err == nil {
			if strings.Contains(strings.ToUpper(reply), "NO") {
				action = effective
				reason = "ne respecte pas la politique définie"
			}
		}
	} else if containsBad(req.Text) && modRank(effective) > 0 {
		action = effective
		reason = "mot-clé détecté"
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

type Config struct {
	Listen           string   `json:"listen"`
	DB               string   `json:"db"`
	OllamaURL        string   `json:"ollama_url"`
	OllamaModel      string   `json:"ollama_model"`
	ModLevel         string   `json:"mod_level"`
	ModPrompt        string   `json:"mod_prompt"`
	IndexTTLHours    int      `json:"index_ttl_hours"`
	AllowCreate      bool     `json:"allow_create"`
	AllowPrivate     bool     `json:"allow_private"`
	PersistIndexes   bool     `json:"persist_indexes"` // default false (in-memory preferred)
	Blocklist        string   `json:"blocklist"`
	Blocklists       []string `json:"blocklists"`
	AutoBluetackL1   bool     `json:"auto_bluetack_level1"`
}

func loadConfig(path string) Config {
	cfg := Config{
		Listen:         ":8080",
		DB:             "f2f.db",
		OllamaModel:    "llama3.2",
		IndexTTLHours:  48,
		ModPrompt:      "Is this message appropriate for a general audience? Answer only YES or NO.",
		AutoBluetackL1: false, // off by default (air-gap friendly)
	}
	if path == "" {
		return cfg
	}
	b, err := os.ReadFile(path)
	if err != nil {
		log.Printf("config %s: %v (using defaults)", path, err)
		return cfg
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		log.Printf("config parse: %v (using defaults)", err)
		return cfg
	}
	log.Printf("loaded config from %s", path)
	return cfg
}

func (s *Server) handleRelay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CommunityID string `json:"community_id"`
		From        string `json:"from"`
		To          string `json:"to"` // empty = broadcast
		Payload     string `json:"payload"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	pubBytes, _ := base64.StdEncoding.DecodeString(req.PublicKey)
	pub := ed25519.PublicKey(pubBytes)
	sig, _ := base64.StdEncoding.DecodeString(req.Signature)
	if !protocol.Verify(pub, req.CommunityID, req.From, req.Timestamp, []byte(req.Payload), sig) {
		s.failAuth(w, r, req.CommunityID)
		return
	}
	// store as a special signal for the recipient(s)
	c := s.getOrCreate(req.CommunityID)
	c.mu.Lock()
	if req.To == "" {
		// broadcast to all known peers except sender
		for id := range c.peers {
			if id != req.From {
				c.signals[id] = append(c.signals[id], SignalMsg{
					From:    req.From,
					Payload: "RELAY " + req.Payload,
					TS:      time.Now().Unix(),
				})
			}
		}
	} else {
		c.signals[req.To] = append(c.signals[req.To], SignalMsg{
			From:    req.From,
			Payload: "RELAY " + req.Payload,
			TS:      time.Now().Unix(),
		})
	}
	c.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	// POST stores encrypted blob, GET returns all blobs for a community (opaque)
	if r.Method == http.MethodPost {
		var req struct {
			CommunityID string `json:"community_id"`
			PeerID      string `json:"peer_id"`
			Blob        string `json:"blob"` // base64
			Timestamp   int64  `json:"timestamp"`
			Signature   string `json:"signature"`
			PublicKey   string `json:"public_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		// verify signature over the blob
		pubBytes, _ := base64.StdEncoding.DecodeString(req.PublicKey)
		pub := ed25519.PublicKey(pubBytes)
		sig, _ := base64.StdEncoding.DecodeString(req.Signature)
		if !protocol.Verify(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Blob), sig) {
			s.failAuth(w, r, req.CommunityID)
			return
		}
		blob, _ := base64.StdEncoding.DecodeString(req.Blob)
		c := s.getOrCreate(req.CommunityID)
		c.mu.Lock()
		c.indexes[req.PeerID] = blob
		if s.persistIndexes {
			s.store.SaveFileIndex(req.CommunityID, req.PeerID, blob)
		}
		c.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// GET — requires the same signature proof as POST
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	tsStr := q.Get("timestamp")
	sigB64 := q.Get("signature")
	pubB64 := q.Get("public_key")
	if cid == "" || peerID == "" || tsStr == "" || sigB64 == "" || pubB64 == "" {
		http.Error(w, "missing auth parameters", http.StatusUnauthorized)
		return
	}
	ts, _ := strconv.ParseInt(tsStr, 10, 64)
	pubBytes, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, cid) {
		return
	}
	payload := []byte("GET /v1/index")
	if !protocol.Verify(ed25519.PublicKey(pubBytes), cid, peerID, ts, payload, sig) {
		s.failAuth(w, r, cid)
		return
	}
	s.clearFailures(clientIP(r), cid)

	c := s.getOrCreate(cid)
	c.mu.RLock()
	if c.banned[peerID] {
		c.mu.RUnlock()
		http.Error(w, "banned", http.StatusForbidden)
		return
	}
	out := make(map[string]string)
	for id, blob := range c.indexes {
		out[id] = base64.StdEncoding.EncodeToString(blob)
	}
	c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *Server) handleWall(w http.ResponseWriter, r *http.Request) {
	cid := r.URL.Query().Get("community_id")
	if cid == "" && r.Method == http.MethodPost {
		var req struct {
			CommunityID string `json:"community_id"`
			Blob        string `json:"blob"` // base64 encrypted wall
			Timestamp   int64  `json:"timestamp"`
			Signature   string `json:"signature"`
			PublicKey   string `json:"public_key"`
			PeerID      string `json:"peer_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		pubBytes, _ := base64.StdEncoding.DecodeString(req.PublicKey)
		pub := ed25519.PublicKey(pubBytes)
		sig, _ := base64.StdEncoding.DecodeString(req.Signature)
		if !protocol.Verify(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Blob), sig) {
			s.failAuth(w, r, req.CommunityID)
			return
		}
		blob, _ := base64.StdEncoding.DecodeString(req.Blob)
		c := s.getOrCreate(req.CommunityID)
		c.mu.Lock()
		c.wall = blob
		c.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// GET with optional offset/limit for progressive loading
	offset := 0
	limit := 50
	fmt.Sscanf(r.URL.Query().Get("offset"), "%d", &offset)
	fmt.Sscanf(r.URL.Query().Get("limit"), "%d", &limit)
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	c := s.getOrCreate(cid)
	c.mu.RLock()
	blob := c.wall
	c.mu.RUnlock()

	// For progressive loading we still return the full encrypted blob;
	// the client decrypts and slices. (Server never sees cleartext.)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"blob":   base64.StdEncoding.EncodeToString(blob),
		"offset": offset,
		"limit":  limit,
	})
}

func validateSecretStrength(secret string) error {
	if len([]rune(secret)) < 18 {
		return fmt.Errorf("secret too short (min 18)")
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

func isSafeImage(data []byte) bool {
	if len(data) < 12 {
		return false
	}
	// PNG
	if bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return true
	}
	// JPEG
	if bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		return true
	}
	// GIF
	if bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")) {
		return true
	}
	// WebP
	if bytes.HasPrefix(data, []byte("RIFF")) && bytes.Contains(data[:12], []byte("WEBP")) {
		return true
	}
	return false
}

func (s *Server) handleImageCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 8<<20)) // max 8 MiB
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}
	if !isSafeImage(data) {
		http.Error(w, "not a safe image", http.StatusBadRequest)
		return
	}
	// return a short hash as proof of validation
	h := sha256.Sum256(data)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status": "ok",
		"hash":   fmt.Sprintf("%x", h[:8]),
	})
}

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
		Name   string `json:"name"`
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	if !s.canCreate(ip) {
		http.Error(w, "too many communities created from this IP", http.StatusTooManyRequests)
		return
	}
	// PoW: client sends challenge+nonce, difficulty 18 (a few seconds on modern CPU)
	challenge := r.Header.Get("X-PoW-Challenge")
	nonce := r.Header.Get("X-PoW-Nonce")
	if challenge == "" || nonce == "" || !verifyPoW(challenge, nonce, 18) {
		http.Error(w, "proof-of-work required", http.StatusBadRequest)
		return
	}
	if err := validateSecretStrength(req.Secret); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Compute CommunityID and mark as approved. Secret is discarded immediately.
	cid := protocol.CommunityID(req.Name, req.Secret)
	c := s.getOrCreate(cid)
	c.mu.Lock()
	if c.creator == "" {
		// placeholder; real creator set on first presence
		log.Printf("community %s approved (secret discarded)", cid[:8])
	s.recordCreate(ip)
	}
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"community_id": cid,
		"status":       "approved",
	})
	// req.Secret is now out of scope and will be GC'd
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	recent, _ := s.metrics.Recent(100)
	anomalies, _ := s.metrics.Anomalies(24, 10)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"recent":    recent,
		"anomalies": anomalies,
	})
}

func (s *Server) handleServerInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"allow_create": s.allowCreate,
	})
}

func (s *Server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.store.ListTemplates()
		if err != nil {
			http.Error(w, "db error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"templates": list})
	case http.MethodPost:
		var req struct {
			Name          string `json:"name"`
			HTML          string `json:"html"`
			CSS           string `json:"css"`
			Author        string `json:"author"`
			PreferredLang string `json:"preferred_lang"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		cleanHTML, cleanCSS, err := templates.Sanitize(req.HTML, req.CSS)
		if err != nil {
			http.Error(w, "rejected: "+err.Error(), http.StatusBadRequest)
			return
		}
		id := fmt.Sprintf("%x", sha256.Sum256([]byte(req.Name+cleanHTML)))[:16]
		if err := s.store.SaveTemplate(id, req.Name, cleanHTML, cleanCSS, req.Author, req.PreferredLang); err != nil {
			http.Error(w, "save failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"id": id, "status": "saved"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleTemplateGet(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "missing id", http.StatusBadRequest)
		return
	}
	name, html, css, lang, err := s.store.GetTemplate(id)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"id": id, "name": name, "html": html, "css": css, "preferred_lang": lang,
	})
}

func (s *Server) handleAlert(w http.ResponseWriter, r *http.Request) {
	alert := s.store.GetSetting("last_alert", "")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"alert": alert})
}

func (s *Server) handleBlocklistUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// simple admin trigger (in production protect this)
	log.Println("manual blocklist update requested")
	// re-use current config values stored somewhere; for prototype we re-read from a known path or skip
	// For now just log and respond
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status": "triggered",
		"note":   "restart or call with config to fully reload; bogons always active",
	})
}

func main() {
	configPath := flag.String("config", os.Getenv("F2F_CONFIG"), "path to JSON config file")
	flag.Parse()

	cfg := loadConfig(*configPath)

	// Environment overrides (useful in systemd)
	if v := os.Getenv("OLLAMA_URL"); v != "" {
		cfg.OllamaURL = v
	}
	if v := os.Getenv("OLLAMA_MODEL"); v != "" {
		cfg.OllamaModel = v
	}
	if v := os.Getenv("F2F_MOD"); v != "" {
		cfg.ModLevel = v
	}
	if v := os.Getenv("F2F_BLOCKLIST"); v != "" {
		cfg.Blocklist = v
	}
	if v := os.Getenv("F2F_DB"); v != "" {
		cfg.DB = v
	}
	if v := os.Getenv("F2F_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if v := os.Getenv("F2F_MOD_PROMPT"); v != "" {
		cfg.ModPrompt = v
	}
	if v := os.Getenv("F2F_AUTO_BLUETACK"); v == "1" || v == "true" {
		cfg.AutoBluetackL1 = true
	}

	s := NewServer(cfg.OllamaURL, cfg.OllamaModel, cfg.DB, cfg.ModLevel, cfg.Blocklist, cfg.Blocklists, cfg.AutoBluetackL1, cfg.AllowCreate, cfg.AllowPrivate, cfg.PersistIndexes)
	if cfg.ModPrompt != "" {
		s.store.SetSetting("mod_prompt", cfg.ModPrompt)
	}

	mux := http.NewServeMux()
	// wrap with blocklist check
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := r.RemoteAddr
		if i := strings.LastIndex(ip, ":"); i > 0 {
			ip = ip[:i]
		}
		if s.bl != nil && s.bl.Contains(ip) {
			http.Error(w, "blocked", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ok")
	})
	mux.HandleFunc("/v1/presence", s.handlePresence)
	mux.HandleFunc("/v1/peers", s.handlePeers)
	mux.HandleFunc("/v1/signal", s.handleSignal)
	mux.HandleFunc("/v1/bot", s.handleBot)
	mux.HandleFunc("/v1/mod", s.handleMod)
	mux.HandleFunc("/v1/role", s.handleRole)
	mux.HandleFunc("/v1/moderate-text", s.handleModerateText)
	mux.HandleFunc("/v1/community/mod", s.handleSetCommunityMod)
	mux.HandleFunc("/v1/blocklist/update", s.handleBlocklistUpdate)
	mux.HandleFunc("/v1/relay", s.handleRelay)
	mux.HandleFunc("/v1/index", s.handleIndex)
	mux.HandleFunc("/v1/wall", s.handleWall)
	mux.HandleFunc("/v1/community/create", s.handleCreateCommunity)
	mux.HandleFunc("/v1/image/check", s.handleImageCheck)
	mux.HandleFunc("/v1/alert", s.handleAlert)
	mux.HandleFunc("/v1/metrics", s.handleMetrics)
	mux.HandleFunc("/v1/info", s.handleServerInfo)
	mux.HandleFunc("/v1/templates", s.handleTemplates)
	mux.HandleFunc("/v1/template", s.handleTemplateGet)

	addr := cfg.Listen
	log.Printf("f2f server on %s (mod=%s, db=%s)", addr, s.modLevel, cfg.DB)
	if s.ollama.Enabled() {
		log.Printf("ollama=%s model=%s", s.ollama.URL, s.ollama.Model)
	}
	log.Fatal(http.ListenAndServe(addr, handler))
}
