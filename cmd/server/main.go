package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	guides "f2f"
	"f2f/internal/blocklist"
	"f2f/internal/bot"
	"f2f/internal/i18n"
	"f2f/internal/protocol"
	"f2f/internal/storage"
	"f2f/internal/templates"
	"f2f/internal/version"

	"golang.org/x/time/rate"
)

type PeerInfo struct {
	PeerID    string `json:"peer_id"`
	Endpoint  string `json:"endpoint"`
	PublicKey string `json:"public_key"` // base64
	Name      string `json:"name,omitempty"`
	LastSeen  int64  `json:"last_seen"`
	Version   string `json:"-"` // claimed build, logs only; not sent to other members
	pub       ed25519.PublicKey
}

type Community struct {
	mu       sync.RWMutex
	peers    map[string]*PeerInfo
	signals  map[string][]SignalMsg
	creator  string
	banned   map[string]bool
	silenced map[string]int64 // peerID -> unix until (0 = permanent)
	indexes  map[string][]byte
	indexTS  map[string]int64
	wall     []byte
	wallRev  uint64 // bumps when a wall record is added or hidden
	peerSeq  int64
	peerLog  []peerEvent // recent presence changes, capped
	peerWake chan struct{}
}

// peerEvent is one presence change pushed to the other members.
// Online is false when the peer leaves, is kicked, or times out.
type peerEvent struct {
	Seq      int64  `json:"seq"`
	PeerID   string `json:"peer_id"`
	Endpoint string `json:"endpoint,omitempty"`
	Name     string `json:"name,omitempty"`
	Online   bool   `json:"online"`
}

type lockout struct {
	failures int
	until    time.Time
	level    int // escalation level
}

// Server is the centralized discovery and signaling node.
// It never sees community secrets or cleartext file indexes.
// Presence is in-memory. Creator, bans, and the encrypted wall are persisted in SQLite.
// A workflow notice is short plaintext in that database until the moderator's client publishes it.
type Server struct {
	mu                     sync.RWMutex
	communities            map[string]*Community
	ollama                 *bot.Connector
	ollamaExpert           *bot.Connector // optional, administrator-selected model for explicit expert requests
	ollamaExpertModel      string         // configured expert tag, including when it matches the standard model
	ollamaDecisionModel    string         // reserved model tag; decision-model behavior is not implemented yet
	botMemory              map[string][]string
	botEpoch               map[string]uint64 // bumps on /clear so an in-flight reply cannot restore that peer
	store                  *storage.Store
	metrics                *storage.MetricsStore
	modLevel               string
	bl                     *blocklist.List
	ipWhitelist            *blocklist.List // nil disables the administrator-configured source-IP whitelist
	lockouts               map[string]*lockout
	ipLimiter              map[string]*rate.Limiter // GET /v1/index, per address
	indexPostLimiter       map[string]*rate.Limiter // POST /v1/index, per address
	templateDropLimiter    map[string]*rate.Limiter // POST /v1/templates/drop, per address
	templateReportLimiter  map[string]*rate.Limiter // theme report and removal, per address
	templatePreviewLimiter map[string]*rate.Limiter // theme swatch reads, per address
	themeRev               string                   // revision of uploaded theme versions
	themeRevReady          bool
	themeRevGen            uint64
	indexReplaceLimiter    map[string]*rate.Limiter // a changed index, per member and community
	modTextLimit           map[string]*rate.Limiter // POST /v1/moderate-text, separate from the index budget
	expertBotLimit         map[string]*rate.Limiter // expensive expert generations, keyed by peer ID
	expertBotSlots         chan struct{}            // at most expertBotConcurrency expert generations; Ollama queues those
	botGenerationLimit     map[string]*rate.Limiter // standard generations, keyed by peer ID
	botSlots               chan struct{}            // bound standard generations sharing the default model
	peerScore              map[string]int
	createCount            map[string][]int64
	maxCreates             int
	indexBytes             int64
	maxClients             int // indexes kept per community, one per allowed client
	indexLevel             string
	indexLevelLog          time.Time
	powChallenges          map[string]time.Time
	allowCreate            bool
	reviewReported         bool
	filterWords            bool // chat word lists; a per-community setting can override this either way
	persistIndexes         bool
	indexTTLHours          int                 // server-side lifetime for submitted search indexes
	terms                  string              // public terms text; empty means none. Set once at startup.
	termsHash              string              // hex SHA-256 of terms; empty when terms is empty
	clientPorts            protocol.PortRanges // empty: clients may advertise any peer port
	dataDir                string              // volume checked by /status; no path is shown to members
	blockFails             int                 // configured blocklists that failed to load
	wallFetches            map[string]*wallFetch
	writeLimiter           map[string]*rate.Limiter // wall, relay, and signal writes; not the index budget
	wallPeerLimiter        map[string]*rate.Limiter // wall appends per signing key
	ollamaWatched          atomic.Bool              // true while the periodic availability watcher is active
	hookMu                 sync.Mutex
	hookOK                 map[string][]time.Time // community -> accepted workflow notices, last hour
	hookFail               map[string][]time.Time // address -> guessed tokens, last minute
	verSeen                map[string]time.Time   // rejected presence already logged this minute
	infoNext               map[string]time.Time   // peer -> next time /info may read the host
	indexAsk               map[string]indexAsk    // community|peer -> next ask when that member has no index
}

// NewServer creates a server with the given configuration.
// allowPrivate controls whether RFC1918 ranges are blocked (false = block them).
func NewServer(ollamaURL, ollamaModel, ollamaExpertModel, dbPath, modLevel, blockFile string, extraLists []string, autoLevel1 bool, allowCreate bool, allowPrivate bool, persistIndexes bool) *Server {
	defaultModel := strings.TrimSpace(ollamaModel)
	if defaultModel == "" {
		defaultModel = "ministral-3:3b"
	}
	store, err := storage.Open(dbPath)
	if err != nil {
		log.Fatalf("sqlite: %v", err)
	}
	if modLevel == "" {
		modLevel = store.GetSetting("mod_level", "off")
	}
	metrics, _ := storage.OpenMetrics(dbPath + ".metrics")
	var expert *bot.Connector
	if strings.TrimSpace(ollamaExpertModel) != "" && strings.TrimSpace(ollamaExpertModel) != defaultModel {
		expert = bot.New(ollamaURL, ollamaExpertModel)
	}
	s := &Server{
		communities:            make(map[string]*Community),
		ollama:                 bot.New(ollamaURL, ollamaModel),
		ollamaExpert:           expert,
		ollamaExpertModel:      strings.TrimSpace(ollamaExpertModel),
		botMemory:              make(map[string][]string),
		store:                  store,
		metrics:                metrics,
		modLevel:               modLevel,
		lockouts:               make(map[string]*lockout),
		ipLimiter:              make(map[string]*rate.Limiter),
		indexPostLimiter:       make(map[string]*rate.Limiter),
		templateDropLimiter:    make(map[string]*rate.Limiter),
		templateReportLimiter:  make(map[string]*rate.Limiter),
		templatePreviewLimiter: make(map[string]*rate.Limiter),
		indexReplaceLimiter:    make(map[string]*rate.Limiter),
		writeLimiter:           make(map[string]*rate.Limiter),
		wallPeerLimiter:        make(map[string]*rate.Limiter),
		expertBotLimit:         make(map[string]*rate.Limiter),
		expertBotSlots:         make(chan struct{}, expertBotConcurrency),
		botGenerationLimit:     make(map[string]*rate.Limiter),
		botSlots:               make(chan struct{}, 2),
		peerScore:              make(map[string]int),
		createCount:            make(map[string][]int64),
		maxCreates:             defaultDailyCreates,
		powChallenges:          make(map[string]time.Time),
		allowCreate:            allowCreate,
		persistIndexes:         persistIndexes,
		indexTTLHours:          defaultIndexTTLHours,
		dataDir:                filepath.Dir(dbPath),
	}
	s.reloadBlocklists(blockFile, extraLists, autoLevel1, allowPrivate)
	s.ensureBuiltinTemplates()
	go s.previewLoop()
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
		// One reachability check per tick, not one per /status, so members cannot hammer Ollama.
		// When startup already found Ollama up, watchOllama does this check more often.
		if !s.ollamaWatched.Load() {
			s.ollama.Healthy()
		}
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
	fails := 0

	// Always include embedded bogons (private ranges optional)
	lists = append(lists, blocklist.EmbeddedBogons(allowPrivate))

	if localFile != "" {
		if l, err := blocklist.LoadFile(localFile); err == nil {
			lists = append(lists, l)
			log.Printf("loaded local blocklist %s", localFile)
		} else {
			fails++
			log.Printf("local blocklist %s: %v", localFile, err)
		}
	}

	if autoLevel1 {
		log.Println("trying Bluetack Level1 (optional)...")
		if l, err := blocklist.Download(blocklist.BluetackLevel1); err == nil {
			lists = append(lists, l)
			log.Println("Bluetack Level1 loaded")
		} else {
			fails++
			log.Printf("Bluetack Level1 skipped: %v", err)
		}
	}

	for _, u := range extra {
		if l, err := blocklist.Download(u); err == nil {
			lists = append(lists, l)
			log.Printf("loaded extra blocklist %s", u)
		} else {
			fails++
			log.Printf("extra blocklist %s: %v", u, err)
		}
	}

	s.mu.Lock()
	s.bl = blocklist.Merge(lists...)
	s.blockFails = fails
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
			peerWake: make(chan struct{}),
		}
		// Permanent indexes stay in SQLite. Loading them here would put them back in RAM.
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

// lockoutAfterFailures is the number of bad signatures, for one address and
// one community, that starts a lockout. The lockout durations stay 5 min to 24 h.
const lockoutAfterFailures = 8

// expertBotConcurrency is how many expert generations may run together.
// A further request is refused here. Ollama queues the ones that were admitted.
const expertBotConcurrency = 4

// maxBotMessageRunes bounds one assistant request. The HTTP body cap is larger.
const maxBotMessageRunes = 8192

// recordFailure counts a bad signature for one address and community.
// Eight failures clear the counter and start a lockout. The lockout grows
// from 5 minutes to 24 hours if the same pair keeps failing.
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
	if lo.failures >= lockoutAfterFailures {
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

// defaultIndexTTLHours is how long this server keeps one client's encrypted
// index when the configuration does not say otherwise. The clock starts at
// the last accepted upload. Nothing stored on the clients is removed.
const defaultIndexTTLHours = 128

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

// presenceTTL is how long a peer stays listed without a new heartbeat.
const presenceTTL int64 = 96

// cleanup drops peers that have not been seen recently and forgets expired
// community-creation challenges.
func (s *Server) cleanup() {
	for range time.Tick(30 * time.Second) {
		cutoff := time.Now().Unix() - presenceTTL
		s.mu.RLock()
		type gone struct {
			c    *Community
			cid  string
			id   string
			seen int64
		}
		var left []gone
		activeBotPeers := make(map[string]bool)
		for cid, c := range s.communities {
			c.mu.Lock()
			for id, p := range c.peers {
				if p.LastSeen < cutoff {
					delete(c.peers, id)
					left = append(left, gone{c, cid, id, p.LastSeen})
				} else {
					activeBotPeers[id] = true
				}
			}
			c.mu.Unlock()
		}
		s.mu.RUnlock()
		s.mu.Lock()
		for peerID := range s.botGenerationLimit {
			if !activeBotPeers[peerID] {
				delete(s.botGenerationLimit, peerID)
			}
		}
		for _, g := range left {
			key := g.cid + "|" + g.id
			next, keep := indexAskAfterLeave(s.indexAsk[key], g.seen)
			if keep {
				if s.indexAsk == nil {
					s.indexAsk = map[string]indexAsk{}
				}
				s.indexAsk[key] = next
			} else {
				delete(s.indexAsk, key)
			}
		}
		s.mu.Unlock()
		for _, g := range left {
			log.Printf("peer %s left %s (timeout)", shortID(g.id), shortID(g.cid))
			s.publishPeer(g.c, peerEvent{PeerID: g.id, Online: false})
		}
		s.cleanupIndexes(s.indexTTLHours)
		s.pruneChallenges(time.Now())
		s.reportIndexPressure(false)
	}
}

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

type PresenceReq struct {
	CommunityID string `json:"community_id"`
	PeerID      string `json:"peer_id"`
	Endpoint    string `json:"endpoint"`
	PublicKey   string `json:"public_key"`
	Name        string `json:"name,omitempty"`
	Version     string `json:"version,omitempty"` // claimed build; not part of the signature
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
}

// clientIP returns the visitor address used for blocklists and rate limits.
// guardRequests stores a forwarded address in the request context when the
// local WSGI wrapper proved it holds the proxy token. Every other caller
// still sees the TCP peer, so a header alone never changes the address.
func clientIP(r *http.Request) string {
	if r != nil {
		if ip, ok := r.Context().Value(clientIPContextKey{}).(string); ok && ip != "" {
			return ip
		}
	}
	return tcpPeerIP(r)
}

// readBody reads at most max bytes.
// tooBig is set when the body is longer, so the rest is never buffered.
func readBody(r io.Reader, max int64) (b []byte, tooBig bool, err error) {
	b, err = io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(b)) > max {
		return nil, true, nil
	}
	return b, false, nil
}

// allowIndex enforces a per-address budget on GET /v1/index only.
// Two requests per second, with a burst of eight, covers a search that
// downloads one community index and still refuses a fetch flood.
// Uploads use allowIndexPost. The search text itself never reaches the server.
func (s *Server) allowIndex(ip string) bool {
	s.mu.Lock()
	if s.ipLimiter == nil {
		s.ipLimiter = make(map[string]*rate.Limiter)
	}
	lim, ok := s.ipLimiter[ip]
	if !ok {
		lim = rate.NewLimiter(2, 8)
		s.ipLimiter[ip] = lim
	}
	s.mu.Unlock()
	return lim.Allow()
}

// indexPostInterval is the steady gap between index uploads from one address.
// indexPostBurst lets a client send one index per community at startup.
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

// allowIndexPost limits how often one address may upload an index.
// The check happens before the body is read, so a loop cannot keep sending
// a large blob. A burst still covers the communities pushed at startup.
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
func (s *Server) allowLimiter(bucket *map[string]*rate.Limiter, key string, limit rate.Limit, burst int) bool {
	s.mu.Lock()
	if *bucket == nil {
		*bucket = make(map[string]*rate.Limiter)
	}
	lim, ok := (*bucket)[key]
	if !ok {
		lim = rate.NewLimiter(limit, burst)
		(*bucket)[key] = lim
	}
	s.mu.Unlock()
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
	if peer == "" || len(peer) > 128 || len(blob) == 0 {
		return http.StatusRequestEntityTooLarge
	}
	if s.persistIndexes && s.store != nil {
		return s.putIndexOnDisk(cid, peer, blob)
	}
	// s.mu before c.mu, same order as cleanupIndexes.
	s.mu.Lock()
	c.mu.Lock()
	if _, exists := c.indexes[peer]; !exists && len(c.indexes) >= s.clientLimit() {
		c.mu.Unlock()
		s.mu.Unlock()
		return http.StatusTooManyRequests
	}
	prev := c.indexes[peer]
	delta := int64(len(blob) - len(prev))
	if s.indexBytes+delta > indexBudget(readAvailableRAM(), s.indexBytes) {
		c.mu.Unlock()
		s.mu.Unlock()
		s.reportIndexPressure(true)
		return http.StatusTooManyRequests
	}
	stored := append([]byte(nil), blob...)
	c.indexes[peer] = stored
	if c.indexTS == nil {
		c.indexTS = make(map[string]int64)
	}
	c.indexTS[peer] = time.Now().Unix()
	s.indexBytes += delta
	c.mu.Unlock()
	s.mu.Unlock()
	s.reportIndexPressure(false)
	return 0
}

// putIndexOnDisk stores one encrypted index in SQLite and drops the bytes.
// The steady-state process no longer holds the blob, which is what frees RAM.
// The client cap and the write share one transaction, so two first uploads
// cannot both pass the cap.
func (s *Server) putIndexOnDisk(cid, peer string, blob []byte) int {
	if int64(len(blob)) > indexBudget(readAvailableRAM(), 0) {
		s.reportIndexPressure(true)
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
	raw, tooBig, err := readBody(r.Body, maxPresenceBody)
	if err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if tooBig {
		http.Error(w, "presence too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req PresenceReq
	if json.Unmarshal(raw, &req) != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	claimed := version.Clip(req.Version)

	pubBytes, err := base64.StdEncoding.DecodeString(req.PublicKey)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "bad public key")
		http.Error(w, "bad public key", http.StatusBadRequest)
		return
	}
	pub := ed25519.PublicKey(pubBytes)

	sig, err := base64.StdEncoding.DecodeString(req.Signature)
	if err != nil {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "bad signature")
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}

	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "too many failures")
		return
	}
	name, nameOK := protocol.CleanNickname(req.Name)
	if !nameOK {
		http.Error(w, "pseudonyme refusé", http.StatusBadRequest)
		return
	}
	payload := protocol.PresenceBody(req.Endpoint, req.PublicKey, name)
	if !protocol.Verify(pub, req.CommunityID, req.PeerID, req.Timestamp, payload, sig) || !samePeer(pub, req.PeerID) {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "invalid signature")
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	s.clearFailures(clientIP(r), req.CommunityID)

	// The advertised port is what other members will dial. When the administrator
	// published ranges, a port outside them is refused before the peer is stored
	// and before a first presence can create the community.
	if !s.clientPorts.EndpointAllowed(req.Endpoint) {
		s.logRejected(req.PeerID, req.CommunityID, claimed, "port not allowed")
		http.Error(w, "port not allowed", http.StatusForbidden)
		return
	}

	c := s.getOrCreate(req.CommunityID)
	c.mu.Lock()
	if c.banned[req.PeerID] {
		c.mu.Unlock()
		s.logRejected(req.PeerID, req.CommunityID, claimed, "banned")
		http.Error(w, "banned", http.StatusForbidden)
		return
	}
	if _, known := c.peers[req.PeerID]; !known && len(c.peers) >= s.clientLimit() {
		c.mu.Unlock()
		s.logRejected(req.PeerID, req.CommunityID, claimed, "community is full")
		http.Error(w, "community is full", http.StatusTooManyRequests)
		return
	}
	if c.creator == "" {
		c.creator = req.PeerID
		s.store.SetCreator(req.CommunityID, req.PeerID)
		log.Printf("community %s creator set to %s", req.CommunityID[:8], req.PeerID[:8])
	}
	c.mu.Unlock()
	s.notePeer(c, req.CommunityID, &PeerInfo{
		PeerID:    req.PeerID,
		Endpoint:  req.Endpoint,
		PublicKey: req.PublicKey,
		Name:      name,
		Version:   claimed,
		LastSeen:  time.Now().Unix(),
		pub:       pub,
	})

	// The version header is the server's own build. A rejected presence never
	// reaches this line. The refresh header asks for this member's index when
	// the stored copy is near expiry, or from time to time when there is none.
	// It does not bypass the index upload limit.
	w.Header().Set(version.Header, version.Current())
	refresh, held := s.indexRefreshValue(c, req.CommunityID, req.PeerID)
	if refresh != "" {
		w.Header().Set(protocol.IndexRefreshHeader, refresh)
	}
	if held {
		w.Header().Set(protocol.IndexHeldHeader, "1")
	}
	// The wall revision and the signal flag let the client skip empty reads.
	// Zero and "0" are real values, so the headers are always set.
	w.Header().Set(protocol.WallRevHeader, strconv.FormatUint(s.wallRevision(c), 10))
	if rev := s.themeCatalogRev(); rev != "" {
		w.Header().Set(protocol.ThemesHeader, rev)
	}
	if s.peerHasSignal(c, req.PeerID) {
		w.Header().Set(protocol.SignalHeader, "1")
	} else {
		w.Header().Set(protocol.SignalHeader, "0")
	}
	w.WriteHeader(http.StatusNoContent)
}

// shortID keeps log lines readable without printing a full peer or community id.
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// notePeer records a heartbeat. A first sight, a new endpoint, a new
// nickname, or a new version is logged and pushed. A plain heartbeat only refreshes LastSeen.
func (s *Server) notePeer(c *Community, cid string, next *PeerInfo) {
	c.mu.Lock()
	prev := c.peers[next.PeerID]
	joined := prev == nil
	changed := joined || prev.Endpoint != next.Endpoint || prev.Name != next.Name || prev.Version != next.Version
	c.peers[next.PeerID] = next
	c.mu.Unlock()
	if !changed {
		return
	}
	if joined {
		log.Printf("peer %s joined %s version %s", shortID(next.PeerID), shortID(cid), next.Version)
	} else {
		log.Printf("peer %s updated in %s version %s", shortID(next.PeerID), shortID(cid), next.Version)
	}
	s.publishPeer(c, peerEvent{
		PeerID:   next.PeerID,
		Endpoint: next.Endpoint,
		Name:     next.Name,
		Online:   true,
	})
}

// publishPeer appends one status change and wakes members waiting on it.
// The log keeps the last 32 events so a client that was briefly away can catch up.
func (s *Server) publishPeer(c *Community, ev peerEvent) {
	c.mu.Lock()
	c.peerSeq++
	ev.Seq = c.peerSeq
	c.peerLog = append(c.peerLog, ev)
	if len(c.peerLog) > 32 {
		c.peerLog = c.peerLog[len(c.peerLog)-32:]
	}
	if c.peerWake == nil {
		c.peerWake = make(chan struct{})
	}
	close(c.peerWake)
	c.peerWake = make(chan struct{})
	c.mu.Unlock()
}

// peerEventsSince returns events newer than since.
// reset is true when the retained log no longer reaches that cursor.
func peerEventsSince(c *Community, since int64) (events []peerEvent, reset bool) {
	if len(c.peerLog) == 0 {
		return nil, false
	}
	if since > 0 && c.peerLog[0].Seq > since+1 {
		return nil, true
	}
	for _, ev := range c.peerLog {
		if ev.Seq > since {
			events = append(events, ev)
		}
	}
	return events, false
}

// handlePeerEvents is a long poll. It returns as soon as a peer joins, leaves,
// or changes name or endpoint, and after 20 seconds if nothing changed.
func (s *Server) handlePeerEvents(w http.ResponseWriter, r *http.Request) {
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
	if !protocol.Verify(ed25519.PublicKey(pubBytes), cid, peerID, ts, []byte("events"), sig) {
		s.failAuth(w, r, cid)
		return
	}
	s.clearFailures(clientIP(r), cid)

	since := int64(0)
	fmt.Sscanf(q.Get("since"), "%d", &since)
	if since < 0 {
		since = 0
	}

	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"events": []peerEvent{}, "seq": 0})
		return
	}

	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for {
		c.mu.Lock()
		events, reset := peerEventsSince(c, since)
		seq := c.peerSeq
		wake := c.peerWake
		if wake == nil {
			wake = make(chan struct{})
			c.peerWake = wake
		}
		c.mu.Unlock()
		if reset || len(events) > 0 {
			if events == nil {
				events = []peerEvent{}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"events": events, "seq": seq, "reset": reset})
			return
		}
		select {
		case <-wake:
			continue
		case <-deadline.C:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"events": []peerEvent{}, "seq": seq, "reset": false})
			return
		case <-r.Context().Done():
			return
		}
	}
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
		if !s.allowWrite(clientIP(r)) {
			http.Error(w, "rate limit", http.StatusTooManyRequests)
			return
		}
		raw, tooBig, err := readBody(r.Body, maxSignalBody)
		if err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if tooBig {
			http.Error(w, "signal too large", http.StatusRequestEntityTooLarge)
			return
		}
		var req SignalReq
		if json.Unmarshal(raw, &req) != nil {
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
		payload := []byte(req.To + "|" + req.Payload)
		if !protocol.Verify(pub, req.CommunityID, req.From, req.Timestamp, payload, sig) || !samePeer(pub, req.From) {
			s.rejectSig(w, r, req.CommunityID)
			return
		}
		c := s.existingCommunity(req.CommunityID)
		if !s.admit(w, c, req.From) {
			return
		}
		c.mu.Lock()
		c.signals[req.To] = clipSignals(append(c.signals[req.To], SignalMsg{
			From:    req.From,
			Payload: req.Payload,
			TS:      time.Now().Unix(),
		}))
		c.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodGet {
		// An unknown community has nothing to drain and must not be created.
		q := r.URL.Query()
		cid := q.Get("community_id")
		peerID := q.Get("peer_id")
		s.mu.RLock()
		c, ok := s.communities[cid]
		s.mu.RUnlock()
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]SignalMsg{})
			return
		}
		ts, _ := strconv.ParseInt(q.Get("timestamp"), 10, 64)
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
		pub := ed25519.PublicKey(pubBytes)
		if !s.checkAuthAllowed(w, r, cid) {
			return
		}
		if !protocol.Verify(pub, cid, peerID, ts, []byte("signal-poll"), sig) || !samePeer(pub, peerID) {
			s.rejectSig(w, r, cid)
			return
		}
		s.clearFailures(clientIP(r), cid)
		if !s.admit(w, c, peerID) {
			return
		}
		c.mu.Lock()
		msgs := c.signals[peerID]
		c.signals[peerID] = nil
		c.mu.Unlock()
		if msgs == nil {
			msgs = []SignalMsg{}
		}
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
		Language    string `json:"language,omitempty"` // unsigned; selects the /help text
		Profile     string `json:"profile,omitempty"`  // default or the configured expert profile
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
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
	if !protocol.Verify(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Message), sig) || !samePeer(pub, req.PeerID) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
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
		if !s.allowNamed(&s.expertBotLimit, req.PeerID, 1.0/30.0, 1) {
			http.Error(w, "expert model rate limit", http.StatusTooManyRequests)
			return
		}
		select {
		case s.expertBotSlots <- struct{}{}:
			defer func() { <-s.expertBotSlots }()
		default:
			http.Error(w, "expert model busy", http.StatusTooManyRequests)
			return
		}
	}
	if profile == "default" && !botSlashCommand(req.Message) && s.ollama.Enabled() {
		if !s.allowNamed(&s.botGenerationLimit, req.PeerID, 1.0/5.0, 1) {
			http.Error(w, "bot rate limit; retry in a few seconds", http.StatusTooManyRequests)
			return
		}
		s.mu.Lock()
		if s.botSlots == nil {
			s.botSlots = make(chan struct{}, 2)
		}
		slots := s.botSlots
		s.mu.Unlock()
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
	if strings.Contains(r.Header.Get("Accept"), "application/x-ndjson") && !botSlashCommand(req.Message) {
		s.streamBotReply(w, r.Context(), req.CommunityID, req.PeerID, req.Message, botLanguage(req.Language), profile)
		return
	}
	reply := s.handleBotMessageProfile(req.CommunityID, req.PeerID, req.Message, botLanguage(req.Language), profile)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"reply": reply,
		"bot":   "f2f-assistant",
	})
}

// streamBotReply sends generated text fragments as newline-delimited JSON events.
func (s *Server) streamBotReply(w http.ResponseWriter, ctx context.Context, cid, peerID, message, lang, profile string) {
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
	reply, err := s.handleBotMessageProfileStream(ctx, cid, peerID, message, lang, profile, writeChunk)
	if err != nil {
		return
	}
	if !strings.HasPrefix(reply, emitted.String()) {
		// A nonstreaming fallback is sent as one final text fragment.
		if err := writeChunk(reply); err != nil {
			return
		}
	} else if len(reply) > emitted.Len() {
		if err := writeChunk(reply[emitted.Len():]); err != nil {
			return
		}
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
	reply, _ := s.handleBotMessageProfileStream(context.Background(), cid, peerID, msg, lang, profile, nil)
	return reply
}

// handleBotMessageProfileStream generates a reply and emits model fragments when requested.
func (s *Server) handleBotMessageProfileStream(ctx context.Context, cid, peerID, msg, lang, profile string, onChunk func(string) error) (string, error) {
	msg = strings.TrimSpace(msg)
	lower := strings.ToLower(msg)

	// Slash commands (always available, no Ollama needed)
	switch {
	case lower == "/help" || lower == "help":
		return i18n.T(lang, "bot_help"), nil
	case lower == "/peers":
		return s.botPeers(cid), nil
	case lower == "/status":
		return s.botStatus(cid, peerID), nil
	case lower == "/info" || strings.HasPrefix(lower, "/info "):
		return s.botInfo(cid, peerID, lower), nil
	case lower == "/claim" || strings.HasPrefix(lower, "/claim "):
		return s.botClaim(cid, peerID), nil
	case lower == "/diag":
		return s.botDiag(cid, peerID), nil
	case lower == "/clear":
		// Drops this peer's recent turns, which are the context the next prompt would send.
		// The chat window itself stays on the client. Other peers are untouched.
		s.forgetAssistantContext(peerID)
		return "", nil
	}

	// Conversation memory. The copy is this call's context even if /clear lands later.
	hist, epoch := s.rememberUserTurn(peerID, msg)

	// Try Ollama if configured. A /clear during the call must not put these turns back.
	if s.ollama.Enabled() {
		var reply string
		var err error
		if onChunk == nil {
			reply, err = s.callOllama(cid, peerID, msg, hist, profile)
		} else {
			reply, err = s.callOllamaStream(ctx, cid, peerID, msg, hist, profile, onChunk)
		}
		if err == nil {
			s.keepBotReply(peerID, reply, epoch)
			return reply, nil
		}
		if reply != "" && onChunk != nil {
			suffix := "\n\n[La génération a été interrompue ; cette réponse est incomplète.]"
			if emitErr := onChunk(suffix); emitErr != nil {
				return "", emitErr
			}
			reply += suffix
			s.keepBotReply(peerID, reply, epoch)
			return reply, nil
		}
		if profile == "expert" {
			return "Le modèle expert n'a pas répondu. Réessaie plus tard ou choisis le modèle standard.", nil
		}
	}

	// Without a working Ollama call there is no free-form answer, only the commands above.
	return "Je suis l'assistant f2f (mode basique, Ollama non disponible). Utilise /help pour les commandes.", nil
}

// forgetAssistantContext drops one peer's recent assistant turns.
// That text is the context pasted into the next prompt when the model is connected.
// The epoch moves forward so a reply already being generated cannot write the turns back.
// The message is not logged. Other peers stay as they are.
func (s *Server) forgetAssistantContext(peerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.botMemory, peerID)
	if s.botEpoch == nil {
		s.botEpoch = map[string]uint64{}
	}
	s.botEpoch[peerID]++
}

// rememberUserTurn stores this peer's line and reports the context generation.
// The history is a copy capped at ten lines, so a later /clear cannot change this call's prompt.
func (s *Server) rememberUserTurn(peerID, msg string) (hist []string, epoch uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.botMemory == nil {
		s.botMemory = map[string][]string{}
	}
	if s.botEpoch == nil {
		s.botEpoch = map[string]uint64{}
	}
	epoch = s.botEpoch[peerID]
	prev := s.botMemory[peerID]
	hist = make([]string, len(prev), len(prev)+1)
	copy(hist, prev)
	hist = append(hist, "User: "+msg)
	if len(hist) > 10 {
		hist = hist[len(hist)-10:]
	}
	s.botMemory[peerID] = append([]string(nil), hist...)
	return hist, epoch
}

// keepBotReply appends the model line only when /clear has not run since epoch.
// A cleared context stays empty. The reply text is not logged.
func (s *Server) keepBotReply(peerID, reply string, epoch uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.botEpoch[peerID] != epoch {
		return false
	}
	if s.botMemory == nil {
		s.botMemory = map[string][]string{}
	}
	s.botMemory[peerID] = append(s.botMemory[peerID], "Bot: "+reply)
	return true
}

// botStatus groups server resources, creator-only RAM detail, Ollama, and service health.
// Paths and raw errors stay out: they would map the machine.
func (s *Server) botStatus(cid, peerID string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Serveur OK | %s\n", version.Current())
	b.WriteString(s.botHostStatus())
	if s.isCreator(cid, peerID) {
		b.WriteString(s.botIndexMemory())
		b.WriteByte('\n')
	}
	b.WriteString(s.ollamaStatus())
	b.WriteByte('\n')
	b.WriteString(s.botServiceLine())
	return b.String()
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

// botHostStatus returns the grouped host-resource section with a trailing newline.
func (s *Server) botHostStatus() string {
	return s.botResourceUsage() + "\n"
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

// isCreator reports whether peerID created this community.
// The SQLite row is the reference when the community is not in memory yet,
// or when its creator has not been copied into the process.
func (s *Server) isCreator(cid, peerID string) bool {
	if peerID == "" || cid == "" {
		return false
	}
	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if ok {
		c.mu.RLock()
		creator := c.creator
		c.mu.RUnlock()
		if creator != "" {
			return creator == peerID
		}
	}
	if s.store == nil {
		return false
	}
	stored, err := s.store.GetCreator(cid)
	return err == nil && stored != "" && stored == peerID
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

// botMemoryReport is the creator-only memory text now included in /status.
// Only the community creator receives the figures.
func (s *Server) botMemoryReport(cid, peerID string) string {
	if !s.isCreator(cid, peerID) {
		return "Cette information est réservée au modérateur de la communauté."
	}
	return s.botIndexMemory()
}

// botPeers lists who is online. Each line adds the version that peer announced.
// An empty claim is shown as unknown. The text is not a proof of the binary.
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
		ver := p.Version
		if ver == "" {
			ver = "unknown"
		}
		short := id
		if len(short) > 8 {
			short = short[:8]
		}
		if p.Name != "" {
			fmt.Fprintf(&b, "- %s (%s) @ %s (vu il y a %ds) version %s\n", p.Name, short, p.Endpoint, time.Now().Unix()-p.LastSeen, ver)
		} else {
			fmt.Fprintf(&b, "- %s @ %s (vu il y a %ds) version %s\n", short, p.Endpoint, time.Now().Unix()-p.LastSeen, ver)
		}
	}
	return b.String()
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
	c.mu.RUnlock()
	if !exists {
		return "Diagnostic : tu n'apparais pas dans la liste des pairs. Le heartbeat fonctionne-t-il ? Vérifie l'URL du serveur et le secret de communauté."
	}
	age := now - p.LastSeen
	if p.LastSeen <= 0 {
		age = -1
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Diagnostic : tu es enregistré (%s).\n", p.Endpoint)
	if age < 0 {
		b.WriteString("Ton dernier signal : instant inconnu.\n")
	} else {
		fmt.Fprintf(&b, "Ton dernier signal : il y a %d s.\n", age)
		if age > diagStaleSeconds {
			b.WriteString("Ce signal est en retard par rapport au rythme habituel (environ 4 s).\n")
		}
	}
	fmt.Fprintf(&b, "Présences : %d récente(s), %d en retard (plus de %d s).", fresh, late, diagStaleSeconds)
	return b.String()
}

// diagStaleSeconds is how long a heartbeat may sit before /diag calls it late.
// Clients refresh presence about every 4 seconds.
const diagStaleSeconds int64 = 15

func (s *Server) callOllama(cid, peerID, msg string, hist []string, profile string) (string, error) {
	var history string
	for _, h := range hist {
		history += h + "\n"
	}
	short := cid
	if len(cid) > 8 {
		short = cid[:8]
	}
	// The sections are chosen here, next to the model call, and sent whole.
	// A client cannot substitute another text. Only the member guides are
	// eligible, plus the moderator guide when this peer moderates the community.
	prompt := bot.BuildPrompt(short, history, msg, guides.Excerpt(msg, s.isCreator(cid, peerID)))
	model := s.ollama
	if profile == "expert" {
		model = s.ollamaExpert
	}
	if model == nil || !model.Enabled() {
		return "", fmt.Errorf("requested model profile is unavailable")
	}
	if profile == "expert" {
		return model.GenerateLong(prompt)
	}
	return model.Generate(prompt)
}

// callOllamaStream sends a contextual prompt to the selected model and relays its fragments.
func (s *Server) callOllamaStream(ctx context.Context, cid, peerID, msg string, hist []string, profile string, onChunk func(string) error) (string, error) {
	var history strings.Builder
	for _, line := range hist {
		history.WriteString(line)
		history.WriteByte('\n')
	}
	short := cid
	if len(short) > 8 {
		short = short[:8]
	}
	prompt := bot.BuildPrompt(short, history.String(), msg, guides.Excerpt(msg, s.isCreator(cid, peerID)))
	model := s.ollama
	if profile == "expert" {
		model = s.ollamaExpert
	}
	if model == nil || !model.Enabled() {
		return "", fmt.Errorf("requested model profile is unavailable")
	}
	if profile == "expert" {
		return model.GenerateLongStreamContext(ctx, prompt, onChunk)
	}
	return model.GenerateStreamContext(ctx, prompt, onChunk)
}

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

// handleLeave drops the signed peer from the community.
// The creator's departure clears the role so a member can take it with /claim.
func (s *Server) handleLeave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cid, peerID, payload, ok := s.readSignedRole(w, r)
	if !ok {
		return
	}
	if payload != "leave" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := s.leavePeer(cid, peerID); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleTransfer moves the creator role to a peer who is currently present.
func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cid, peerID, payload, ok := s.readSignedRole(w, r)
	if !ok {
		return
	}
	target, found := strings.CutPrefix(payload, "transfer|")
	if !found || !validPeerID(target) || target == peerID {
		http.Error(w, "pair invalide", http.StatusBadRequest)
		return
	}
	if err := s.transferCreator(cid, peerID, target); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// readSignedRole checks a role action and returns the community, the peer, and the signed payload.
func (s *Server) readSignedRole(w http.ResponseWriter, r *http.Request) (cid, peerID, payload string, ok bool) {
	var req struct {
		CommunityID string `json:"community_id"`
		PeerID      string `json:"peer_id"`
		Payload     string `json:"payload"`
		Timestamp   int64  `json:"timestamp"`
		Signature   string `json:"signature"`
		PublicKey   string `json:"public_key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !validPeerID(req.PeerID) || len(req.Payload) > 160 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	pubBytes, err := base64.StdEncoding.DecodeString(req.PublicKey)
	sig, sigErr := base64.StdEncoding.DecodeString(req.Signature)
	if err != nil || sigErr != nil || len(pubBytes) != ed25519.PublicKeySize ||
		!protocol.Verify(ed25519.PublicKey(pubBytes), req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Payload), sig) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	return req.CommunityID, req.PeerID, req.Payload, true
}

// validPeerID rejects empty or oversized peer identifiers.
func validPeerID(id string) bool {
	if len(id) < 8 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// leavePeer removes the peer and, when they were the creator, opens the role.
func (s *Server) leavePeer(cid, peerID string) error {
	c := s.getOrCreate(cid)
	c.mu.Lock()
	// A ban already blocks the peer. Leaving still drops presence and the file
	// index so that member can exit the community from their own client.
	delete(c.peers, peerID)
	blob := c.indexes[peerID]
	delete(c.indexes, peerID)
	delete(c.indexTS, peerID)
	wasCreator := c.creator == peerID
	if wasCreator {
		c.creator = ""
	}
	c.mu.Unlock()
	if len(blob) > 0 {
		s.mu.Lock()
		s.indexBytes -= int64(len(blob))
		if s.indexBytes < 0 {
			s.indexBytes = 0
		}
		s.mu.Unlock()
	}
	if wasCreator {
		if err := s.store.SetCreator(cid, ""); err != nil {
			return err
		}
		log.Printf("creator %s left %s; role is open for /claim", peerID[:8], cid[:8])
	} else {
		log.Printf("peer %s left %s", peerID[:8], cid[:8])
	}
	if err := s.store.DeleteFileIndex(cid, peerID); err != nil {
		log.Printf("index delete %s: %v", cid[:8], err)
	}
	s.publishPeer(c, peerEvent{PeerID: peerID, Online: false})
	return nil
}

// transferCreator gives the creator role to a peer who is present and not banned.
func (s *Server) transferCreator(cid, from, target string) error {
	c := s.getOrCreate(cid)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.creator != from {
		return fmt.Errorf("pas le modérateur")
	}
	if c.banned[target] {
		return fmt.Errorf("pair banni")
	}
	if _, online := c.peers[target]; !online {
		return fmt.Errorf("ce pair n'est pas en ligne")
	}
	c.creator = target
	if err := s.store.SetCreator(cid, target); err != nil {
		c.creator = from
		return err
	}
	log.Printf("creator of %s transferred from %s to %s", cid[:8], from[:8], target[:8])
	return nil
}

// botClaim gives the vacant creator role to the signed peer.
// A community that already has a creator refuses the command.
func (s *Server) botClaim(cid, peerID string) string {
	if !validPeerID(peerID) {
		return "Identité illisible."
	}
	c := s.getOrCreate(cid)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.banned[peerID] {
		return "Tu es banni de cette communauté."
	}
	if c.creator == peerID {
		return "Tu es déjà le modérateur de la communauté."
	}
	if c.creator != "" {
		return "Cette communauté a déjà un modérateur."
	}
	c.creator = peerID
	if err := s.store.SetCreator(cid, peerID); err != nil {
		c.creator = ""
		return "Le rôle n'a pas pu être enregistré. Réessaie."
	}
	log.Printf("creator of %s claimed by %s", cid[:8], peerID[:8])
	return "Tu es maintenant le modérateur de la communauté. Les actions de modération sont disponibles."
}

func (s *Server) handleRole(w http.ResponseWriter, r *http.Request) {
	// GET /v1/role?community_id=...&peer_id=... (signed)
	q := r.URL.Query()
	cid := q.Get("community_id")
	peerID := q.Get("peer_id")
	// minimal check
	role := "member"
	if s.isCreator(cid, peerID) {
		role = "creator"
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
	Listen              string   `json:"listen"`
	DB                  string   `json:"db"`
	OllamaURL           string   `json:"ollama_url"`
	OllamaModel         string   `json:"ollama_model"`
	OllamaExpertModel   string   `json:"ollama_expert_model,omitempty"`
	OllamaDecisionModel string   `json:"ollama_decision_model,omitempty"`
	ModLevel            string   `json:"mod_level"`
	ModPrompt           string   `json:"mod_prompt"`
	IndexTTLHours       int      `json:"index_ttl_hours"`
	MaxClients          int      `json:"max_clients"` // clients, and therefore indexes, allowed in one community
	AllowCreate         bool     `json:"allow_create"`
	ReviewReported      bool     `json:"review_reported"`
	FilterWords         bool     `json:"filter_words"` // chat word lists; preset true, so only an explicit false turns them off
	AllowPrivate        bool     `json:"allow_private"`
	PersistIndexes      bool     `json:"persist_indexes"` // default false (in-memory preferred)
	Blocklist           string   `json:"blocklist"`
	Blocklists          []string `json:"blocklists"`
	IPWhitelist         []string `json:"ip_whitelist,omitempty"`
	AutoBluetackL1      bool     `json:"auto_bluetack_level1"`
	Terms               string   `json:"terms"` // public terms; omitted uses defaultTerms, empty disables them
	ProxyToken          string   `json:"proxy_token,omitempty"`
	ClientPorts         []string `json:"client_ports,omitempty"` // peer ports clients may use; empty means any
}

func loadConfig(path string) Config {
	cfg := Config{
		Listen:         ":8080",
		DB:             "f2f.db",
		OllamaModel:    "ministral-3:3b",
		IndexTTLHours:  defaultIndexTTLHours,
		MaxClients:     defaultMaxClients,
		ModPrompt:      "Refuse only explicit sex, violence, threats, and hate. Everything else is allowed, including announcements and jokes.",
		AutoBluetackL1: false, // off by default (air-gap friendly)
		Terms:          defaultTerms,
		FilterWords:    true, // omitted key stays on; "filter_words": false is the off switch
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
	expandConfigPaths(&cfg)
	log.Printf("loaded config from %s", path)
	return cfg
}

func (s *Server) handleRelay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowWrite(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	raw, tooBig, err := readBody(r.Body, maxRelayBody)
	if err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if tooBig {
		http.Error(w, "relay too large", http.StatusRequestEntityTooLarge)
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
	if json.Unmarshal(raw, &req) != nil {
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
	if !protocol.Verify(pub, req.CommunityID, req.From, req.Timestamp, []byte(req.Payload), sig) || !samePeer(pub, req.From) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	// Fan-out stays the same. The community must already exist from presence.
	c := s.existingCommunity(req.CommunityID)
	if !s.admit(w, c, req.From) {
		return
	}
	c.mu.Lock()
	if req.To != "" {
		if _, present := c.peers[req.To]; !present || req.To == req.From {
			c.mu.Unlock()
			http.Error(w, "relay recipient is not present", http.StatusNotFound)
			return
		}
	}
	if req.To == "" {
		// broadcast to all known peers except sender
		for id := range c.peers {
			if id != req.From {
				c.signals[id] = clipSignals(append(c.signals[id], SignalMsg{
					From:    req.From,
					Payload: "RELAY " + req.Payload,
					TS:      time.Now().Unix(),
				}))
			}
		}
	} else {
		c.signals[req.To] = clipSignals(append(c.signals[req.To], SignalMsg{
			From:    req.From,
			Payload: "RELAY " + req.Payload,
			TS:      time.Now().Unix(),
		}))
	}
	c.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	// POST stores an encrypted file index, GET returns the community's blobs.
	// Search queries are not sent here; this only bounds the stored accelerator.
	// Uploads have their own budget so a fetch flood and an upload flood do not share it.
	if r.Method == http.MethodPost {
		if !s.allowIndexPost(clientIP(r)) {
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
		body, tooBig, err := readBody(r.Body, budget+budget/3+65536)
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
		if !protocol.Verify(pub, req.CommunityID, req.PeerID, req.Timestamp, []byte(req.Blob), sig) || !samePeer(pub, req.PeerID) {
			s.rejectSig(w, r, req.CommunityID)
			return
		}
		blob, err := base64.StdEncoding.DecodeString(req.Blob)
		if err != nil || len(blob) == 0 {
			http.Error(w, "index too large", http.StatusRequestEntityTooLarge)
			return
		}
		c := s.existingCommunity(req.CommunityID)
		if !s.admit(w, c, req.PeerID) {
			return
		}
		// The same bytes only move the receipt time. They do not count as a
		// replacement, and the blob is not copied again.
		if s.sameIndex(c, req.CommunityID, req.PeerID, blob) {
			s.touchIndex(c, req.CommunityID, req.PeerID)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !s.allowIndexReplace(req.PeerID, req.CommunityID) {
			http.Error(w, "rate limit", http.StatusTooManyRequests)
			return
		}
		if code := s.putIndex(c, req.CommunityID, req.PeerID, blob); code != 0 {
			http.Error(w, "index refused", code)
			return
		}
		log.Printf("index received from %s in %s (%d bytes)", shortID(req.PeerID), shortID(req.CommunityID), len(blob))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !s.allowIndex(clientIP(r)) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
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
	pub := ed25519.PublicKey(pubBytes)
	if !protocol.Verify(pub, cid, peerID, ts, payload, sig) || !samePeer(pub, peerID) {
		s.rejectSig(w, r, cid)
		return
	}
	s.clearFailures(clientIP(r), cid)

	s.mu.RLock()
	c, ok := s.communities[cid]
	s.mu.RUnlock()
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{})
		return
	}
	if !s.admit(w, c, peerID) {
		return
	}
	blobs := map[string][]byte{}
	if s.persistIndexes && s.store != nil {
		loaded, err := s.store.LoadFileIndexes(cid)
		if err != nil {
			http.Error(w, "index unavailable", http.StatusInternalServerError)
			return
		}
		blobs = loaded
	} else if ok {
		c.mu.RLock()
		for id, blob := range c.indexes {
			blobs[id] = blob
		}
		c.mu.RUnlock()
	}
	out := make(map[string]string, len(blobs))
	for id, blob := range blobs {
		out[id] = base64.StdEncoding.EncodeToString(blob)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

// wallFetch remembers recent GET /v1/wall times for one address and community.
type wallFetch struct {
	at     []time.Time
	logged time.Time
	spamAt time.Time
}

// wallFetchLimit is how many reloads of one community from one address
// fit in a minute before the server calls it spam. A client asks about
// twice a minute, so this still leaves room for a few older-page clicks.
const wallFetchLimit = 12

// noteWallFetch counts a wall reload.
// One line per minute records that this address read this community, with the count.
// Past wallFetchLimit the line says spam, still at most once a minute.
// The ciphertext is never included.
func (s *Server) noteWallFetch(cid, ip string) {
	const window = time.Minute
	now := time.Now()
	key := ip + "|" + cid
	s.mu.Lock()
	if s.wallFetches == nil {
		s.wallFetches = map[string]*wallFetch{}
	}
	f := s.wallFetches[key]
	if f == nil {
		f = &wallFetch{}
		s.wallFetches[key] = f
	}
	cut := now.Add(-window)
	kept := f.at[:0]
	for _, t := range f.at {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	f.at = append(kept, now)
	n := len(f.at)
	spam := n > wallFetchLimit && (f.spamAt.IsZero() || now.Sub(f.spamAt) >= window)
	routine := !spam && (f.logged.IsZero() || now.Sub(f.logged) >= window)
	if spam {
		f.spamAt = now
		f.logged = now
	} else if routine {
		f.logged = now
	}
	if len(s.wallFetches) > 2048 {
		for k, e := range s.wallFetches {
			if len(e.at) == 0 || !e.at[len(e.at)-1].After(cut) {
				delete(s.wallFetches, k)
			}
		}
	}
	s.mu.Unlock()
	if spam {
		log.Printf("wall reload spam %s from %s: %d requests in 1 min", shortID(cid), ip, n)
		return
	}
	if routine {
		word := "requests"
		if n == 1 {
			word = "request"
		}
		log.Printf("wall reload %s from %s: %d %s in 1 min", shortID(cid), ip, n, word)
	}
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
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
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
		pubBytes, err := base64.StdEncoding.DecodeString(req.PublicKey)
		sig, sigErr := base64.StdEncoding.DecodeString(req.Signature)
		if err != nil || sigErr != nil || len(pubBytes) != ed25519.PublicKeySize ||
			!protocol.Verify(ed25519.PublicKey(pubBytes), cid, req.PeerID, req.Timestamp, []byte(req.Name), sig) {
			http.Error(w, "invalid signature", http.StatusUnauthorized)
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
	level, pct, _, _ := s.indexUse()
	json.NewEncoder(w).Encode(map[string]any{
		"allow_create":         s.allowCreate,
		"review_reported":      s.reviewReported,
		"filter_words":         s.filterWords,
		"index_memory":         level,
		"index_memory_percent": pct,
		"ollama":               s.ollama.Enabled(),
		"ollama_up":            s.ollama.Up(),
		"ollama_expert":        s.ollamaExpert != nil && s.ollamaExpert.Enabled(),
		"terms_sha256":         s.termsHash,
		"client_ports":         s.clientPorts.Pairs(),
		"themes_rev":           s.themeCatalogRev(),
	})
}

// ensureBuiltinTemplates stores light and dark so every server offers them.
func (s *Server) ensureBuiltinTemplates() {
	for _, t := range templates.Builtins() {
		if err := s.store.SaveTemplate(t.ID, t.Name, "", t.CSS, "f2f", ""); err != nil {
			log.Printf("builtin template %s: %v", t.ID, err)
		}
	}
}

func (s *Server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.store.ListTemplates()
		if err != nil {
			http.Error(w, "db error", http.StatusInternalServerError)
			return
		}
		history, err := s.store.ListTemplateHistory()
		if err != nil {
			log.Printf("template history: %v", err)
			history = map[string][]templates.Upload{}
		}
		if history == nil {
			history = map[string][]templates.Upload{}
		}
		reported, err := s.store.ListReportedTemplateIDs()
		if err != nil {
			log.Printf("template reports: %v", err)
			reported = []string{}
		}
		if reported == nil {
			reported = []string{}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"templates": templates.Merge(list),
			"history":   history,
			"reported":  reported,
		})
	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, int64(templates.MaxTemplateSize)+8192)
		var req struct {
			Name          string `json:"name"`
			HTML          string `json:"html"`
			CSS           string `json:"css"`
			Author        string `json:"author"`
			PreferredLang string `json:"preferred_lang"`
			PeerID        string `json:"peer_id"`
			Timestamp     int64  `json:"timestamp"`
			Signature     string `json:"signature"`
			PublicKey     string `json:"public_key"`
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
		// The id follows the capitalized name, so a later upload of the same
		// page under "asimov" or "Asimov" updates one row.
		req.Name = templates.CapitalizeName(req.Name)
		if req.Name == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		id := templates.ID(req.Name, cleanHTML)
		// A signature names the peer who uploaded this page. A missing signature
		// still saves the theme, with no user. A bad one is refused before the save,
		// so a label in author cannot be stored as that user.
		uploader, ok := s.signedTemplateUploader(w, r, id, req.PeerID, req.Signature, req.PublicKey, req.Timestamp)
		if !ok {
			return
		}
		// The same id means the same name and the same page, so this save is an
		// update. A new id is an add. The check happens before the row is written.
		op := "add"
		existed, err := s.store.TemplateExists(id)
		if err != nil {
			log.Printf("template exists %s: %v", id, err)
		} else if existed {
			op = "update"
		}
		if err := s.store.SaveTemplate(id, req.Name, cleanHTML, cleanCSS, req.Author, req.PreferredLang); err != nil {
			http.Error(w, "save failed", http.StatusInternalServerError)
			return
		}
		// The first signed peer stays. A later upload does not replace that user.
		if uploader != "" {
			if err := s.store.NoteTemplateUploader(id, uploader); err != nil {
				log.Printf("template uploader %s: %v", id, err)
			}
		}
		// The menu keeps one row. The history tooltip still needs this upload.
		if err := s.store.NoteTemplateUpload(req.Name, id, op, time.Now().Unix()); err != nil {
			log.Printf("template history %s: %v", req.Name, err)
		}
		// The id can stay the same while the picture changes, so the swatch
		// is rebuilt now. A failure leaves the theme saved; the daily pass retries.
		s.refreshTemplatePreview(id)
		s.forgetThemeCatalog()
		// The next info or presence reply carries this revision, which is how
		// connected clients learn that a theme was added or saved again.
		log.Printf("template %s %s, revision %s", id, op, s.themeCatalogRev())
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"id": id, "status": "saved"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// allowTemplateDrop limits duplicate cleanup to a few calls per address.
// The menu asks once when it sees an older copy. A burst covers two clients
// opening the page together.
func (s *Server) allowTemplateDrop(ip string) bool {
	return s.allowLimiter(&s.templateDropLimiter, ip, rate.Every(10*time.Second), 3)
}

// templateDropID accepts the ids this server stores: a short hex hash, or a
// built-in name made of letters. Anything else is ignored.
func templateDropID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return true
}

// handleTemplateDrop removes older copies of one capitalized theme name.
// An id is deleted only when a newer row already has that name. light and dark
// are never part of that set. Each kept row is stored under the capitalized label.
func (s *Server) handleTemplateDrop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.allowTemplateDrop(clientIP(r)) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req struct {
		Drop []string `json:"drop"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Drop) == 0 || len(req.Drop) > 32 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	list, err := s.store.ListTemplates()
	if err != nil {
		http.Error(w, "db error", http.StatusInternalServerError)
		return
	}
	shown, replace := templates.Collapse(list)
	var deleted []string
	for _, id := range req.Drop {
		if !templateDropID(id) {
			continue
		}
		if _, ok := replace[id]; !ok {
			continue
		}
		if err := s.store.DeleteTemplate(id); err != nil {
			continue
		}
		deleted = append(deleted, id)
	}
	for _, row := range shown {
		id, name := row["id"], row["name"]
		if !templateDropID(id) || name == "" {
			continue
		}
		if err := s.store.RenameTemplate(id, name); err != nil {
			log.Printf("template rename %s: %v", id, err)
		}
	}
	s.forgetThemeCatalog()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"deleted": deleted})
}

func (s *Server) handleTemplateGet(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		http.Error(w, "missing id", http.StatusBadRequest)
		return
	}
	if b, ok := templates.Lookup(id); ok {
		log.Printf("template %s downloaded by %s", id, clientIP(r))
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"id": id, "name": b.Name, "html": "", "css": b.CSS, "preferred_lang": "",
		})
		return
	}
	name, html, css, lang, err := s.store.GetTemplate(id)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	log.Printf("template %s downloaded by %s", id, clientIP(r))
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
	if v := os.Getenv("OLLAMA_EXPERT_MODEL"); v != "" {
		cfg.OllamaExpertModel = v
	}
	if v := os.Getenv("F2F_MOD"); v != "" {
		cfg.ModLevel = v
	}
	if v := os.Getenv("F2F_BLOCKLIST"); v != "" {
		cfg.Blocklist = v
	}
	if v, ok := os.LookupEnv("F2F_IP_WHITELIST"); ok {
		cfg.IPWhitelist = nil
		if strings.TrimSpace(v) != "" && !strings.EqualFold(strings.TrimSpace(v), "none") {
			for _, cidr := range strings.Split(v, ",") {
				cfg.IPWhitelist = append(cfg.IPWhitelist, strings.TrimSpace(cidr))
			}
		}
	}
	if v := os.Getenv("F2F_DB"); v != "" {
		cfg.DB = v
	}
	if v := os.Getenv("F2F_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if v := os.Getenv("F2F_PROXY_TOKEN"); v != "" {
		cfg.ProxyToken = strings.TrimSpace(v)
	}
	if v := os.Getenv("F2F_MOD_PROMPT"); v != "" {
		cfg.ModPrompt = v
	}
	if v := os.Getenv("F2F_AUTO_BLUETACK"); v == "1" || v == "true" {
		cfg.AutoBluetackL1 = true
	}
	if v := os.Getenv("F2F_MAX_CLIENTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.MaxClients = n
		}
	}
	if v := os.Getenv("F2F_INDEX_TTL_HOURS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.IndexTTLHours = n
		}
	}
	expandConfigPaths(&cfg)
	cfg.ProxyToken = strings.TrimSpace(cfg.ProxyToken)
	if cfg.ProxyToken != "" && !listenIsLocalOnly(cfg.Listen) {
		log.Fatalf("proxy token requires a unix socket or a loopback listen address, got %s", cfg.Listen)
	}
	if dir := filepath.Dir(cfg.DB); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			log.Fatalf("database directory: %v", err)
		}
	}

	var ipWhitelist *blocklist.List
	if len(cfg.IPWhitelist) > 0 {
		var err error
		ipWhitelist, err = blocklist.ParseCIDRs(cfg.IPWhitelist)
		if err != nil {
			log.Fatalf("invalid ip_whitelist configuration: %v", err)
		}
	}
	s := NewServer(cfg.OllamaURL, cfg.OllamaModel, cfg.OllamaExpertModel, cfg.DB, cfg.ModLevel, cfg.Blocklist, cfg.Blocklists, cfg.AutoBluetackL1, cfg.AllowCreate, cfg.AllowPrivate, cfg.PersistIndexes)
	if cfg.IndexTTLHours <= 0 {
		cfg.IndexTTLHours = defaultIndexTTLHours
	}
	s.indexTTLHours = cfg.IndexTTLHours
	s.cleanupIndexes(s.indexTTLHours)
	s.ipWhitelist = ipWhitelist
	s.ollamaDecisionModel = cfg.OllamaDecisionModel
	termsText, termsHash, termsTooLong := prepareTerms(cfg.Terms)
	cfg.Terms = termsText
	s.terms = termsText
	s.termsHash = termsHash
	s.reviewReported = cfg.ReviewReported
	s.filterWords = cfg.FilterWords
	ranges, skipped := protocol.ParsePortRanges(cfg.ClientPorts)
	for _, entry := range skipped {
		log.Printf("client ports: ignored %q", entry)
	}
	s.clientPorts = ranges
	s.maxClients = cfg.MaxClients
	if s.maxClients <= 0 {
		s.maxClients = defaultMaxClients
	}
	logStartupConfig(cfg, s.modLevel, s.maxClients, s.ollama, termsTooLong)
	if s.ollama.Enabled() {
		s.ollamaWatched.Store(true)
		go s.watchOllama(nil)
	}
	if s.ollamaExpert != nil && s.ollamaExpert.Enabled() {
		s.ollamaExpert.Healthy()
		go s.watchOllamaConnector(s.ollamaExpert, nil)
	}
	s.reportIndexPressure(false)
	if cfg.ModPrompt != "" {
		s.store.SetSetting("mod_prompt", cfg.ModPrompt)
	}

	mux := http.NewServeMux()
	// Apply source-IP policy before routing any HTTP endpoint.
	handler := guardRequests(s, cfg.ProxyToken, mux)

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ok")
	})
	mux.HandleFunc("/v1/presence", s.handlePresence)
	mux.HandleFunc("/v1/peers", s.handlePeers)
	mux.HandleFunc("/v1/peer-events", s.handlePeerEvents)
	mux.HandleFunc("/v1/signal", s.handleSignal)
	mux.HandleFunc("/v1/bot", s.handleBot)
	mux.HandleFunc("/v1/mod", s.handleMod)
	mux.HandleFunc("/v1/role", s.handleRole)
	mux.HandleFunc("/v1/moderate-text", s.handleModerateText)
	mux.HandleFunc("/v1/community/mod", s.handleSetCommunityMod)
	mux.HandleFunc("/v1/community/wall-post", s.handleWallPost)
	mux.HandleFunc("/v1/community/word-filter", s.handleWordFilter)
	mux.HandleFunc("/v1/blocklist/update", s.handleBlocklistUpdate)
	mux.HandleFunc("/v1/relay", s.handleRelay)
	mux.HandleFunc("/v1/index", s.handleIndex)
	mux.HandleFunc("/v1/wall", s.handleWall)
	mux.HandleFunc("/v1/community/hook", s.handleCommunityHook)
	mux.HandleFunc("/v1/hook/", s.handleHookIngest)
	mux.HandleFunc("/v1/community/challenge", s.handleCommunityChallenge)
	mux.HandleFunc("/v1/community/create", s.handleCreateCommunity)
	mux.HandleFunc("/v1/community/leave", s.handleLeave)
	mux.HandleFunc("/v1/community/transfer", s.handleTransfer)
	mux.HandleFunc("/v1/image/check", s.handleImageCheck)
	mux.HandleFunc("/v1/alert", s.handleAlert)
	mux.HandleFunc("/v1/metrics", s.handleMetrics)
	mux.HandleFunc("/v1/info", s.handleServerInfo)
	mux.HandleFunc("/v1/terms", s.handleTerms)
	mux.HandleFunc("/v1/templates", s.handleTemplates)
	mux.HandleFunc("/v1/templates/drop", s.handleTemplateDrop)
	mux.HandleFunc("/v1/templates/report", s.handleTemplateReport)
	mux.HandleFunc("/v1/templates/reports", s.handleTemplateReports)
	mux.HandleFunc("/v1/templates/ignore", s.handleTemplateIgnore)
	mux.HandleFunc("/v1/templates/remove", s.handleTemplateRemove)
	mux.HandleFunc("/v1/template/preview", s.handleTemplatePreview)
	mux.HandleFunc("/v1/template", s.handleTemplateGet)

	ln, err := listenAddr(cfg.Listen)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.Listen, err)
	}
	log.Printf("f2f server on %s (mod=%s, db=%s)", cfg.Listen, s.modLevel, cfg.DB)
	log.Fatal(http.Serve(ln, handler))
}

// configBanner is the rule that opens and closes the startup configuration block.
// The two lines have the same width so the block stays visible among the other logs.
const configBanner = "================ configuration ================"

// logStartupConfig prints the settings that change how this process behaves,
// between two rules so the block is not mixed with the other startup lines.
// The Ollama endpoint, including whether it answers, is part of that block.
// The moderation prompt and the terms text are left out. Each extra blocklist URL is already logged when it loads.
// termsTooLong is true when the configured text exceeded the cap and was dropped.
// It returns true when the configured model is ready.
func logStartupConfig(cfg Config, mod string, maxClients int, c *bot.Connector, termsTooLong bool) bool {
	if mod == "" {
		mod = "off"
	}
	create := "disabled"
	if cfg.AllowCreate {
		create = "allowed"
	}
	review := "off"
	if cfg.ReviewReported {
		review = "on"
	}
	private := "blocked"
	if cfg.AllowPrivate {
		private = "allowed"
	}
	indexes := "in memory, up to half the available RAM"
	if cfg.PersistIndexes {
		indexes = "on disk"
	}
	block := strings.TrimSpace(cfg.Blocklist)
	if block == "" {
		block = "none"
	}
	level1 := "off"
	if cfg.AutoBluetackL1 {
		level1 = "on"
	}
	// off evaluates nothing. Any other level asks Ollama when an endpoint is
	// configured, and otherwise matches a short keyword list.
	moderation := "text moderation " + mod
	if mod != "off" {
		via := "keywords"
		if c != nil && c.Enabled() {
			via = "ollama"
		}
		moderation += " via " + via
	}
	log.Println(configBanner)
	log.Printf("[config] listen %s", cfg.Listen)
	forwarded := "off"
	if strings.TrimSpace(cfg.ProxyToken) != "" {
		forwarded = "on for the local reverse proxy"
	}
	log.Printf("[config] forwarded client IP %s", forwarded)
	log.Printf("[config] database %s", cfg.DB)
	log.Printf("[config] metrics %s.metrics", cfg.DB)
	log.Printf("[config] %s", moderation)
	log.Printf("[config] community creation %s", create)
	log.Printf("[config] reported-wall review %s", review)
	words := "off"
	if cfg.FilterWords {
		words = "on"
	}
	log.Printf("[config] word filter %s", words)
	log.Printf("[config] private ranges %s", private)
	clientPorts, _ := protocol.ParsePortRanges(cfg.ClientPorts)
	log.Printf("[config] client ports %s", protocol.FormatPortRanges(clientPorts))
	log.Printf("[config] file indexes %s, %d per community", indexes, maxClients)
	log.Printf("[config] server index expiry %d hours", cfg.IndexTTLHours)
	log.Printf("[config] local blocklist %s", block)
	log.Printf("[config] extra blocklists %d", len(cfg.Blocklists))
	whitelist := "off"
	if len(cfg.IPWhitelist) > 0 {
		whitelist = fmt.Sprintf("on (%d ranges)", len(cfg.IPWhitelist))
	}
	log.Printf("[config] IP whitelist %s", whitelist)
	log.Printf("[config] bluetack level1 %s", level1)
	terms := "none"
	if termsTooLong {
		terms = "too long, ignored"
	} else if cfg.Terms != "" {
		terms = "set"
	}
	log.Printf("[config] terms %s", terms)
	up := logOllamaStartup(c)
	expertModel := strings.TrimSpace(cfg.OllamaExpertModel)
	defaultModel := strings.TrimSpace(cfg.OllamaModel)
	if defaultModel == "" {
		defaultModel = "ministral-3:3b"
	}
	switch {
	case expertModel == "" || expertModel == defaultModel:
		log.Printf("[config] ollama expert model disabled")
	case c == nil || !c.Enabled():
		log.Printf("[config] ollama expert model configured but ollama is disabled (%s)", expertModel)
	default:
		log.Printf("[config] ollama expert model configured (%s)", expertModel)
	}
	log.Println(strings.Repeat("=", len(configBanner)))
	return up
}

// ollamaWatchInterval is how often a connector that answered at startup is checked again.
// Tests shorten it. One server-side probe, not one per /status.
var ollamaWatchInterval = time.Minute

// logOllamaStartup says whether the connector has an address and whether it answers.
// The line belongs in the configuration block. A missing URL is not a failure.
// A configured URL is checked once. It returns true only when that check succeeded,
// which is when later changes are watched.
func logOllamaStartup(c *bot.Connector) bool {
	if c == nil || !c.Enabled() {
		log.Printf("[config] ollama not configured")
		return false
	}
	if c.Healthy() {
		log.Printf("[config] ollama ok (model %s)", c.Model)
		return true
	}
	log.Printf("[config] ollama not ready (model %s)", c.Model)
	return false
}

// watchOllama tracks an enabled connector from its current state, including startup failure.
// It logs when the endpoint stops answering and when it answers again.
// A closed stop channel ends the loop. A nil channel watches until the process exits.
// Healthy updates the failure flag /status already shows, without a line on every probe.
func (s *Server) watchOllama(stop <-chan struct{}) {
	s.watchOllamaConnector(s.ollama, stop)
}

// watchOllamaConnector polls one configured model and logs only readiness transitions.
func (s *Server) watchOllamaConnector(connector *bot.Connector, stop <-chan struct{}) {
	if connector == nil || !connector.Enabled() {
		return
	}
	up := connector.Up()
	ticker := time.NewTicker(ollamaWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			next := connector.Healthy()
			if next == up {
				continue
			}
			up = next
			if next {
				log.Printf("ollama: ready again (model %s)", connector.Model)
				continue
			}
			log.Printf("ollama: not ready (model %s)", connector.Model)
		}
	}
}
