//go:build linux

package main

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"f2f/internal/blocklist"
	"f2f/internal/bot"
	"f2f/internal/protocol"
	"f2f/internal/storage"
	"f2f/internal/update"
	"golang.org/x/time/rate"
)

type PeerInfo struct {
	PeerID         string `json:"peer_id"`
	Endpoint       string `json:"endpoint"`
	PublicEndpoint string `json:"public_endpoint,omitempty"`
	PublicIP       string `json:"public_ip,omitempty"` // observed source IP, not a dial port
	PublicKey      string `json:"public_key"`          // base64
	Name           string `json:"name,omitempty"`
	LastSeen       int64  `json:"last_seen"`
	Version        string `json:"version"` // claimed build; unsigned, a log hint
	Compat         int    `json:"compat"`  // claimed direct-link number; 0 if the peer announced none
	pub            ed25519.PublicKey
}

type Community struct {
	mu      sync.RWMutex
	peers   map[string]*PeerInfo
	signals map[string][]SignalMsg
	// relaySeen bounds accepted relay signatures for idempotent retries.
	relaySeen            map[string]time.Time
	creator              string
	communityKey         string // base64 public key derived from the current community secret
	previousCommunityKey string // base64 public key of the previous secret, accepted during grace
	secretGeneration     int
	createdAt            int64
	rotatedAt            int64
	rekeyBlob            []byte
	banned               map[string]bool
	silenced             map[string]int64 // peerID -> unix until (0 = permanent)
	indexes              map[string][]byte
	indexTS              map[string]int64
	wall                 []byte
	wallRev              uint64 // bumps when a wall record is added or hidden
	peerSeq              int64
	peerLog              []peerEvent // recent presence changes, capped
	peerWake             chan struct{}
	// Voice signaling and the optional server-side room roster are deliberately
	// separate from text signals. Voice payloads remain opaque to the server.
	voiceSignals map[string][]SignalMsg
	voiceSeen    map[string]time.Time
	voiceRoom    map[string]int64
	voiceRoomRev uint64
	// claimAnnounced remembers the last version and compat published for a
	// peer. A claim-only change is stored at once, but it is logged and
	// pushed at most once per claimAnnounceGap so a member cannot fill the
	// event log by rewriting an unsigned claim.
	claimAnnounced map[string]claimAnnounce
}

// peerEvent is one presence change pushed to the other members.
// Online is false when the peer leaves, is kicked, or times out.
type peerEvent struct {
	Seq            int64  `json:"seq"`
	PeerID         string `json:"peer_id"`
	Endpoint       string `json:"endpoint,omitempty"`
	PublicEndpoint string `json:"public_endpoint,omitempty"`
	PublicIP       string `json:"public_ip,omitempty"`
	Name           string `json:"name,omitempty"`
	Version        string `json:"version,omitempty"`
	Compat         int    `json:"compat"`
	Online         bool   `json:"online"`
}

type lockout struct {
	failures int
	until    time.Time
	updated  time.Time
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
	ollamaDecision         *bot.Connector // optional decision model; loaded, but YES/NO still uses the standard model
	ollamaDecisionModel    string         // configured decision tag, kept even when the endpoint is missing
	ollamaTranscribe       *bot.Connector // optional speech model; nil when transcription is disabled
	ollamaTranscribeModel  string         // configured speech tag, kept even when the endpoint is missing
	transcribeLimit        map[string]*rate.Limiter
	transcribeSlots        chan struct{}
	transcribeBusy         map[string]bool
	transcribeMu           sync.Mutex
	transcribeLoadMu       sync.Mutex // one audio-model load or unload at a time
	transcribeHolds        map[string]time.Time
	transcribeResident     bool
	transcribeUnloadTimer  *time.Timer
	transcribeUnloadGen    uint64
	botMemory              map[string][]string // community ID + NUL + peer ID -> recent turns
	botEpoch               map[string]uint64   // same key; bumps on /clear to block stale replies
	botNotice              map[string]string   // same key; context warning for the next reply
	store                  *storage.Store
	metrics                *storage.MetricsStore
	modLevel               string
	bl                     *blocklist.List
	blockFile              string          // local blocklist path, kept so a manual reload can reread it
	blockExtra             []string        // extra remote lists
	blockAuto              bool            // automatic Bluetack Level1
	allowPrivate           bool            // RFC1918 ranges stay reachable
	allowLoopback          bool            // direct loopback clients are allowed only when explicitly enabled
	hooksDisabled          bool            // forge webhooks refused when the administrator turns allow_hooks off
	transcribeDisabled     bool            // transcription refused when the administrator turns allow_transcribe off
	filesDisabled          bool            // file search and sharing refused when the administrator turns allow_files off
	listenAddr             string          // configured listen address, used only for the moderator exposure warning
	proxyConfigured        bool            // a reverse-proxy token is set
	exposure               []exposureItem  // moderator-only deployment warnings
	exposurePort           int             // TCP port named by the last firewall reading
	serverAllowHTTP        bool            // server update policy accepts an HTTP source
	ipWhitelist            *blocklist.List // nil disables the administrator-configured source-IP whitelist
	lockouts               map[string]*lockout
	ipLimiter              map[string]*rate.Limiter // GET /v1/index, per address
	indexPostLimiter       map[string]*rate.Limiter // POST /v1/index, per address
	templateWriteLimiter   map[string]*rate.Limiter // template upload and image check, per address
	templateDropLimiter    map[string]*rate.Limiter // POST /v1/templates/drop, per address
	templateReportLimiter  map[string]*rate.Limiter // theme report and removal, per address
	templatePreviewLimiter map[string]*rate.Limiter // theme swatch reads, per address
	indexReplaceLimiter    map[string]*rate.Limiter // a changed index, per member and community
	modTextLimit           map[string]*rate.Limiter // POST /v1/moderate-text, separate from the index budget
	expertBotLimit         map[string]*rate.Limiter // expensive expert generations, keyed by peer ID
	expertBotSlots         chan struct{}            // at most expertBotConcurrency expert generations; Ollama queues those
	botGenerationLimit     map[string]*rate.Limiter // standard generations, keyed by peer ID
	botSlots               chan struct{}            // bound standard generations sharing the default model
	createCount            map[string][]int64
	maxCreates             int
	indexBytes             int64
	maxClients             int   // indexes kept per community, one per allowed client
	maxIndexBlob           int   // largest encrypted file index, in bytes
	maxWallRecord          int   // largest decoded wall record, in bytes
	maxWallChain           int64 // largest stored wall chain, in bytes
	maxWallCount           int   // wall records kept for one community
	maxWallRequest         int64 // POST /v1/wall body cap, derived from the record size
	indexLevel             string
	indexLevelLog          time.Time
	powChallenges          map[string]time.Time
	powLimiters            [powLimiterShards]*rate.Limiter // bounded challenge buckets
	allowCreate            bool
	communityItemsDisabled bool
	silenceDuration        time.Duration
	reviewReported         bool
	filterWords            bool // chat word lists; a per-community setting can override this either way
	persistIndexes         bool
	indexTTLHours          int                 // server-side lifetime for submitted search indexes
	terms                  string              // public terms text; empty means none. Set once at startup.
	termsHash              string              // hex SHA-256 of terms; empty when terms is empty
	clientPorts            protocol.PortRanges // empty: clients may advertise any peer port
	clientUpdates          update.Policy       // imposed client update policy, published by /v1/info
	dataDir                string              // volume checked by /status; no path is shown to members
	blockFails             int                 // configured blocklists that failed to load
	wallFetches            map[string]*wallFetch
	writeLimiter           map[string]*rate.Limiter // wall, relay, and signal writes; not the index budget
	postLimiter            map[string]*rate.Limiter // all public POST requests, including malformed or unknown routes
	wallPeerLimiter        map[string]*rate.Limiter // wall appends per signing key
	wallReadLimiter        map[string]*rate.Limiter // GET /v1/wall, per address
	themeModerators        map[string]bool          // peer ids that may ignore or remove a reported theme
	peerEventPeer          map[string]int           // community|peer -> concurrent /v1/peer-events holds
	peerEventIP            map[string]int           // address -> concurrent /v1/peer-events holds
	voiceWriteLimiter      map[string]*rate.Limiter // voice signaling writes per address
	voicePeerWriteLimiter  map[string]*rate.Limiter // voice signaling writes per member/community
	voiceReadLimiter       map[string]*rate.Limiter // voice signaling and roster reads
	voiceRoomLimiter       map[string]*rate.Limiter // room join/leave writes
	voiceRoomMetadata      string                   // client, hybrid, or server roster policy
	proxyFront             bool                     // true when a local reverse proxy is the public entry
	ollamaWatched          atomic.Bool              // true while the periodic availability watcher is active
	hookMu                 sync.Mutex
	hookOK                 map[string][]time.Time // community -> accepted workflow notices, last hour
	hookFail               map[string][]time.Time // address -> guessed tokens, last minute
	verSeen                map[string]time.Time   // rejected presence already logged this minute
	infoNext               map[string]time.Time   // peer -> next time /info may read the host
	indexAsk               map[string]indexAsk    // community|peer -> next ask when that member has no index
	metricsInterval        time.Duration          // sample and resource-log period; a multiple of 8 minutes
	prevGoTicks            int64                  // previous server CPU ticks, or -1 before the first sample
	prevUsageAt            time.Time              // time of the previous process reading
	botMu                  sync.Mutex             // bot identity and warn tickets
	botID                  *protocol.PeerIdentity // server-held key that signs warn reports
	botTickets             map[string]botTicket   // one-time warn tickets, keyed by the ticket itself
}

// NewServer creates a server with the given configuration.
// allowPrivate controls whether RFC1918 ranges are blocked (false = block them).
// allowLoopback controls whether direct loopback clients are allowed (false = block them).
func NewServer(ollamaURL, ollamaModel, ollamaExpertModel, dbPath, modLevel, blockFile string, extraLists []string, autoLevel1 bool, allowCreate bool, allowPrivate bool, persistIndexes bool, allowLoopback bool) *Server {
	defaultModel := strings.TrimSpace(ollamaModel)
	if defaultModel == "" {
		defaultModel = "ministral-3:3b"
	}
	store, err := storage.Open(dbPath)
	if err != nil {
		log.Fatalf("sqlite %s: %v%s", dbPath, err, sqlitePathNote(dbPath))
	}
	if modLevel == "" {
		var settingErr error
		modLevel, settingErr = store.GetSettingE("mod_level", "off")
		if settingErr != nil {
			log.Fatalf("sqlite setting %s: %v%s", dbPath, settingErr, sqlitePathNote(dbPath))
		}
	}
	metrics, metricsErr := storage.OpenMetrics(dbPath + ".metrics")
	if metricsErr != nil {
		// Metrics are optional; keep the community server available, but make a
		// disabled metrics database visible instead of silently losing it.
		log.Printf("metrics database %s: %v", dbPath+".metrics", metricsErr)
	}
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
		botNotice:              make(map[string]string),
		store:                  store,
		metrics:                metrics,
		modLevel:               modLevel,
		lockouts:               make(map[string]*lockout),
		ipLimiter:              make(map[string]*rate.Limiter),
		indexPostLimiter:       make(map[string]*rate.Limiter),
		templateWriteLimiter:   make(map[string]*rate.Limiter),
		templateDropLimiter:    make(map[string]*rate.Limiter),
		templateReportLimiter:  make(map[string]*rate.Limiter),
		templatePreviewLimiter: make(map[string]*rate.Limiter),
		indexReplaceLimiter:    make(map[string]*rate.Limiter),
		writeLimiter:           make(map[string]*rate.Limiter),
		postLimiter:            make(map[string]*rate.Limiter),
		wallPeerLimiter:        make(map[string]*rate.Limiter),
		wallReadLimiter:        make(map[string]*rate.Limiter),
		themeModerators:        map[string]bool{},
		peerEventPeer:          map[string]int{},
		peerEventIP:            map[string]int{},
		voiceWriteLimiter:      make(map[string]*rate.Limiter),
		voicePeerWriteLimiter:  make(map[string]*rate.Limiter),
		voiceReadLimiter:       make(map[string]*rate.Limiter),
		voiceRoomLimiter:       make(map[string]*rate.Limiter),
		voiceRoomMetadata:      protocol.VoiceMetadataHybrid,
		expertBotLimit:         make(map[string]*rate.Limiter),
		expertBotSlots:         make(chan struct{}, expertBotConcurrency),
		botGenerationLimit:     make(map[string]*rate.Limiter),
		botSlots:               make(chan struct{}, 2),
		transcribeLimit:        make(map[string]*rate.Limiter),
		transcribeSlots:        make(chan struct{}, voiceTranscribeConcurrency),
		transcribeBusy:         make(map[string]bool),
		transcribeHolds:        make(map[string]time.Time),
		createCount:            make(map[string][]int64),
		maxCreates:             defaultDailyCreates,
		powChallenges:          make(map[string]time.Time),
		allowCreate:            allowCreate,
		persistIndexes:         persistIndexes,
		indexTTLHours:          defaultIndexTTLHours,
		dataDir:                filepath.Dir(dbPath),
		blockFile:              blockFile,
		blockExtra:             append([]string(nil), extraLists...),
		blockAuto:              autoLevel1,
		allowPrivate:           allowPrivate,
		allowLoopback:          allowLoopback,
	}
	s.reloadBlocklists(blockFile, extraLists, autoLevel1, allowPrivate, allowLoopback)
	s.ensureBotIdentity()
	s.ensureBuiltinTemplates()
	go s.previewLoop()
	go s.cleanup()
	go s.purgeMetrics()
	s.prevGoTicks = -1
	return s
}

// newCommunity builds an in-memory community from persisted public state.
func newCommunity(creator, communityKey string, bans map[string]bool) *Community {
	if bans == nil {
		bans = make(map[string]bool)
	}
	return &Community{
		peers:          make(map[string]*PeerInfo),
		signals:        make(map[string][]SignalMsg),
		relaySeen:      make(map[string]time.Time),
		creator:        creator,
		communityKey:   communityKey,
		banned:         bans,
		silenced:       make(map[string]int64),
		indexes:        make(map[string][]byte),
		indexTS:        make(map[string]int64),
		peerWake:       make(chan struct{}),
		claimAnnounced: make(map[string]claimAnnounce),
		voiceSignals:   make(map[string][]SignalMsg),
		voiceSeen:      make(map[string]time.Time),
		voiceRoom:      make(map[string]int64),
	}
}

var errCommunityExists = errors.New("community already exists")

// readCommunity loads persisted public community state without changing the
// server's in-memory map. It is used by presence before a community is known
// to be active, so a rejected proof cannot leave a newly loaded row behind.
func (s *Server) readCommunity(cid string) (*Community, error) {
	if s.store == nil {
		return nil, errors.New("community store unavailable")
	}
	st, err := s.store.GetCommunityRotation(cid)
	if err != nil {
		return nil, err
	}
	bans, err := s.store.LoadBans(cid)
	if err != nil {
		return nil, err
	}
	// Permanent indexes stay in SQLite. Loading them here would put them back in RAM.
	c := newCommunity(st.Creator, st.PublicKey, bans)
	c.previousCommunityKey = st.PreviousKey
	c.secretGeneration = st.Generation
	c.createdAt = st.CreatedAt
	c.rotatedAt = st.RotatedAt
	c.rekeyBlob = append([]byte(nil), st.RekeyBlob...)
	return c, nil
}

// loadCommunity loads an approved community without creating it.
// SQLite errors are returned so callers fail closed instead of joining blindly.
func (s *Server) loadCommunity(cid string) (*Community, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.communities[cid]; ok {
		return c, nil
	}
	c, err := s.readCommunity(cid)
	if err != nil {
		return nil, err
	}
	if s.communities == nil {
		s.communities = make(map[string]*Community)
	}
	s.communities[cid] = c
	return c, nil
}

// createApprovedCommunity inserts and loads a community in one critical section.
// It never updates a row that already exists.
func (s *Server) createApprovedCommunity(cid, creator, communityKey string) (*Community, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store == nil {
		return nil, errors.New("community store unavailable")
	}
	if _, ok := s.communities[cid]; ok {
		return nil, errCommunityExists
	}
	if _, _, err := s.store.GetCommunity(cid); err == nil {
		return nil, errCommunityExists
	} else if !errors.Is(err, storage.ErrCommunityNotFound) {
		return nil, err
	}
	if err := s.store.CreateCommunity(cid, creator, communityKey); err != nil {
		return nil, err
	}
	c := newCommunity(creator, communityKey, nil)
	s.communities[cid] = c
	return c, nil
}

// checkLockout reports whether the IP+community is currently locked out.
// Expired entries stay until retention cleanup so failure escalation is not reset.
func (s *Server) checkLockout(ip, cid string) (blocked bool, retryAfter time.Duration) {
	key := ip + "|" + cid
	now := time.Now()
	s.mu.Lock()
	lo := s.lockouts[key]
	if lo != nil && !lo.until.IsZero() && now.Before(lo.until) {
		blocked = true
		retryAfter = lo.until.Sub(now)
	}
	s.mu.Unlock()
	return blocked, retryAfter
}

const (
	// lockoutAfterFailures is the number of bad signatures, for one address and
	// one community, that starts a lockout. The lockout durations stay 5 min to 24 h.
	lockoutAfterFailures = 8
	// maxLockoutEntries bounds memory used by arbitrary source/community pairs.
	maxLockoutEntries = 4096
	// lockoutRetention preserves escalation across even the longest lockout.
	lockoutRetention = 7 * 24 * time.Hour
)

// pruneLockoutsLocked removes entries inactive for longer than the retention
// period and evicts the oldest entries when the map reaches its cap. Active
// lockouts and recent counters are retained to preserve escalation. The caller
// must hold s.mu for writing.
func (s *Server) pruneLockoutsLocked(now time.Time) {
	for key, lo := range s.lockouts {
		if lo == nil {
			delete(s.lockouts, key)
			continue
		}
		if !lo.until.IsZero() && now.Before(lo.until) {
			continue
		}
		lastSeen := lo.updated
		if lastSeen.IsZero() {
			lastSeen = lo.until
		}
		if !lastSeen.IsZero() && now.Sub(lastSeen) > lockoutRetention {
			delete(s.lockouts, key)
		}
	}
	for len(s.lockouts) >= maxLockoutEntries {
		oldestKey := ""
		var oldest time.Time
		for key, lo := range s.lockouts {
			if lo == nil || (!lo.until.IsZero() && now.Before(lo.until)) {
				continue
			}
			updated := lo.updated
			if updated.IsZero() {
				updated = lo.until
			}
			if oldestKey == "" || updated.Before(oldest) {
				oldestKey, oldest = key, updated
			}
		}
		if oldestKey == "" {
			return
		}
		delete(s.lockouts, oldestKey)
	}
}

// recordFailure counts a bad signature for one address and community.
// Eight failures clear the counter and start a lockout. The lockout grows
// from 5 minutes to 24 hours if the same pair keeps failing.
func (s *Server) recordFailure(ip, cid string) {
	key := ip + "|" + cid
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lockouts == nil {
		s.lockouts = make(map[string]*lockout)
	}
	s.pruneLockoutsLocked(now)
	lo, ok := s.lockouts[key]
	if !ok {
		// If every retained entry is still active, do not evict a live lockout
		// just to make room for another attacker-chosen source/community pair.
		if len(s.lockouts) >= maxLockoutEntries {
			return
		}
		lo = &lockout{updated: now}
		s.lockouts[key] = lo
	}
	lo.updated = now
	lo.failures++
	log.Printf("client auth failure from %s on community %s (count=%d)", ip, shortID(cid), lo.failures)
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
		lo.until = now.Add(durations[idx])
		log.Printf("lockout %s community %s level %d for %v", ip, shortID(cid), lo.level, durations[idx])
	}
}

// clearFailures resets the failure counter after a successful auth.
func (s *Server) clearFailures(ip, cid string) {
	key := ip + "|" + cid
	s.mu.Lock()
	delete(s.lockouts, key)
	s.mu.Unlock()
}

// clientIP returns the visitor address used for blocklists and rate limits.
// guardRequests stores a forwarded address in the request context when the
// local reverse proxy proved it holds the proxy token. Every other caller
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

// failAuth records one bad signature and answers 401.
func (s *Server) failAuth(w http.ResponseWriter, r *http.Request, cid string) {
	ip := clientIP(r)
	s.recordFailure(ip, cid)
	http.Error(w, "invalid signature", http.StatusUnauthorized)
}

// checkAuthAllowed refuses a request whose address is still locked out.
// The key is clientIP, the same address failAuth records, including a
// forwarded visitor behind the local proxy and a full IPv6 address.
func (s *Server) checkAuthAllowed(w http.ResponseWriter, r *http.Request, cid string) bool {
	ip := clientIP(r)
	if blocked, retry := s.checkLockout(ip, cid); blocked {
		w.Header().Set("Retry-After", fmt.Sprintf("%.0f", retry.Seconds()))
		http.Error(w, "too many failures", http.StatusTooManyRequests)
		return false
	}
	return true
}

// shortID keeps log lines readable without printing a full peer or community id.
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// validPeerID rejects empty or oversized peer identifiers.
func validPeerID(id string) bool {
	return protocol.ValidPeerID(id)
}
