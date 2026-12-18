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
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"f2f/internal/client"
	"f2f/internal/files"
	"f2f/internal/i18n"
	"f2f/internal/imageutil"
	"f2f/internal/index"
	"f2f/internal/invite"
	"f2f/internal/protocol"
	"f2f/internal/session"
	"f2f/internal/templates"
	"golang.org/x/time/rate"
)

type CommunityConfig struct {
	Name   string `json:"name"`
	Secret string `json:"secret"`
	ID     string `json:"id"`
}

type SharedDir struct {
	Path      string `json:"path"`
	Community string `json:"community,omitempty"` // empty = all communities; otherwise restricted to this community name or ID
}

// httpClient is used for all server calls. Timeout avoids hanging the UI.
var httpClient = &http.Client{Timeout: 15 * time.Second}

// maxBotStreamPreview bounds repeated cumulative snapshots sent to the browser.
const maxBotStreamPreview = 16 << 10

type BackupOffer struct {
	Community string `json:"community"`
	QuotaGB   int    `json:"quota_gb"` // space offered
	UsedGB    int    `json:"used_gb"`
}

type BackupJob struct {
	Path      string `json:"path"`
	Community string `json:"community"`
	Status    string `json:"status"` // "pending", "syncing", "ok"
}

type Config struct {
	ServerURL         string            `json:"server_url"`
	Communities       []CommunityConfig `json:"communities"`
	SharedDirs        []SharedDir       `json:"shared_dirs"`
	DownloadDir       string            `json:"download_dir,omitempty"`
	ShareDownloads    bool              `json:"share_downloads,omitempty"`
	ListenAddr        string            `json:"listen_addr"`
	RecentPeers       map[string]string `json:"recent_peers"`
	Avatar            string            `json:"avatar"`
	UIToken           string            `json:"ui_token"`
	HookTokens        map[string]string `json:"hook_tokens,omitempty"` // community id -> workflow token; same sensitivity as the community secret
	PeerID            string            `json:"peer_id,omitempty"`
	PrivateKey        string            `json:"private_key,omitempty"` // hex Ed25519 private key; same file as the community secrets
	MaxFileSize       int64             `json:"max_file_size"`
	RateLimitGlobal   int64             `json:"rate_limit_global"`
	RateLimitPerPeer  int64             `json:"rate_limit_per_peer"`
	IndexPollSeconds  int               `json:"index_poll_seconds"`
	Language          string            `json:"language"`
	TemplateID        string            `json:"template_id"`
	Nickname          string            `json:"nickname,omitempty"`
	IndexPaused       bool              `json:"index_paused,omitempty"`
	GitRemote         string            `json:"git_remote,omitempty"`
	GitBranch         string            `json:"git_branch,omitempty"`
	GitAutoCheck      bool              `json:"git_auto_check,omitempty"`
	PersistChatOutbox bool              `json:"persist_chat_outbox,omitempty"`
	MaxDownloads      int               `json:"max_downloads,omitempty"`  // 0 means defaultMaxDownloads
	MaxUploads        int               `json:"max_uploads,omitempty"`    // 0 means defaultMaxUploads
	UploadMBps        int               `json:"upload_mbps,omitempty"`    // 0 means unlimited; a set cap is mebibytes per second, at least 1
	TermsAccepted     string            `json:"terms_accepted,omitempty"` // hex SHA-256 of the server terms this user accepted
	// Experimental distributed backup
	BackupOffers []BackupOffer `json:"backup_offers,omitempty"`
	BackupJobs   []BackupJob   `json:"backup_jobs,omitempty"`
}

// Client is the main f2f peer.
// It maintains presence, P2P connections, file transfers (including multi-source
// with automatic source switching and peer scoring), chat/wall, and a local web UI.
type Client struct {
	mu              sync.RWMutex
	identity        *protocol.PeerIdentity
	config          Config
	peers           map[string][]PeerView
	profiles        map[string]peerProfile // peer -> name and picture, kept after they leave
	profileAt       map[string]time.Time   // peer -> last profile accepted
	profileSent     map[string]string      // peer -> hash of the profile last sent
	linkCommunity   map[string]string      // peer -> community used to reach them
	profileRev      uint64                 // bumps when a stored name or picture changes
	templateDropKey string                 // last duplicate set already sent to the server
	templateStamp   string                 // id and stylesheet hash of the appearance on screen
	templateCheckMu sync.Mutex             // one active-theme check at a time
	themeRev        string                 // last theme-version revision already compared
	themeRevWanted  string                 // latest revision the server announced
	themeRevBusy    bool                   // one theme-version read at a time
	sawThemeRev     bool                   // server announced a theme revision
	themeListAsked  bool                   // startup theme list request already logged
	themeRevLogged  bool                   // startup theme revision already logged
	conns           map[string]*session.SecureConn
	dialing         map[string]bool // community + peer keys currently being connected
	relayMode       map[string]bool
	muted           map[string]bool
	chat            map[string][]ChatMsg
	wall            map[string][]ChatMsg
	fileIdx         map[string]files.FileMeta
	trigramIdx      map[string][]string // trigram -> file names
	downloads       map[string]*Download
	uploads         map[string]*Download
	searchResults   map[string][]SearchHit
	networkIdx      map[string][]networkFile // community id -> names from the server index
	networkIdxAt    map[string]time.Time
	chatOutbox      []ChatDelivery
	seenDeliveries  map[string]time.Time
	outboxSaveMu    sync.Mutex
	indexPushMu     sync.Mutex           // serializes the record of what was last uploaded
	indexRefreshAt  map[string]time.Time // community|kind -> last upload started because the server asked
	wallAnnounced   map[string]string    // community -> wall revision last seen on presence
	wallSynced      map[string]string    // community -> revision of the last successful download
	sawWallRev      bool                 // presence carried a wall revision
	signalWait      map[string]bool      // community -> server has a signal queued
	signalBusy      map[string]bool      // community -> a signal read is already running
	sawSignalHint   bool                 // presence carried the signal flag
	searchStatus    string
	searchQuery     string
	searchKind      string
	searchUntil     time.Time
	searchSeen      map[string]time.Time
	lastUISearch    time.Time
	lastGitUpdate   time.Time
	lastGitCheck    time.Time
	gitCheckNote    string
	gitAutoWake     chan struct{}
	peerScores      map[string]int64
	rateGlobal      *rate.Limiter
	rateGlobalBps   int64 // byte rate of rateGlobal; rebuilt when the cap changes
	ratePerPeer     map[string]*rate.Limiter
	ln              net.Listener
	listenMu        sync.Mutex          // serializes the peer listener bind and a later rebind
	clientPorts     protocol.PortRanges // empty: the server has not restricted peer ports
	pm              map[string][]ChatMsg
	serverOK        bool
	serverDetail    string
	serverChecked   time.Time
	serverLatency   time.Duration
	reviewReported  bool
	ollamaOn        bool // server has an Ollama-compatible endpoint configured
	ollamaUp        bool // that endpoint has answered
	ollamaExpert    bool // server administrator configured an optional expert profile
	moderator       bool
	creatorOf       map[string]bool
	modPolicy       map[string]communityPolicy
	wallModOnly     map[string]bool     // community -> members cannot publish
	wallBanned      map[string]bool     // community -> this client cannot publish
	wallBannedPeers map[string][]string // community -> peers whose posting privilege is revoked
	wallAuthor      map[string]string   // community -> moderator peer id
	filterWords     bool                // server default for chat word lists; true until /v1/info says otherwise
	wordFilter      map[string]string   // community -> explicit "on" or "off"; absent follows filterWords
	hookOn          map[string]bool     // last pull: the server still has a workflow address
	hookPulling     atomic.Bool
	indexMemory     string
	indexMemoryPct  int
	indexJobs       int
	indexStarted    time.Time
	indexPaused     atomic.Bool
	wallLoading     map[string]bool
	wallRev         map[string]uint64   // local edits since the process started
	wallAck         map[string]uint64   // revision last confirmed by a server exchange
	wallUp          map[string]bool     // last finished exchange succeeded
	wallSeen        map[string]bool     // an exchange has finished at least once
	wallPushN       map[string]int      // uploads still in flight
	wallSentRev     map[string]uint64   // revision of the last accepted upload
	wallSentSum     map[string][32]byte // ciphertext hash of that upload
	wallHasOlder    map[string]bool     // community -> messages exist before the ones shown
	wallSum         map[string][32]byte // last downloaded tip hash, so an unchanged wall stays quiet
	wallTip         map[string]string   // community -> chain tip the next append must name
	wallQueue       map[string][]wallJob
	wallReports     map[string][]wallReport // community -> newest reports first; local only
	wallSeeded      map[string]bool         // local history already copied onto an empty chain
	wallFlush       sync.Mutex              // one wall upload at a time, including the synchronous leave push
	lastWallReact   time.Time
	termsHash       string // hex SHA-256 from the last /v1/info that also returned a matching text
	termsText       string // public terms for termsHash; empty when the server publishes none
	serverVer       string // last server version logged after an accepted presence
}

type Download struct {
	Name     string `json:"name"`
	PeerID   string `json:"peer_id"`
	Offset   int64  `json:"offset"`
	Total    int64  `json:"total"`
	Speed    int64  `json:"speed"`  // bytes/s (approx)
	Status   string `json:"status"` // "queued", "active", "paused", "done", "error"
	Path     string `json:"path"`
	Started  int64  `json:"started"`
	LastData int64  `json:"last_data"`
	// End is the exclusive offset of a partial request. Zero means read through EOF.
	End int64 `json:"-"`
	// Length is the upload range. Zero means through EOF.
	Length int64 `json:"-"`
	// LocalPath is the file an upload reads. It is not sent to the browser.
	LocalPath string `json:"-"`
	// QueuedAt orders the waiting list. A paused transfer is skipped, not a roadblock.
	QueuedAt int64 `json:"-"`
	// Gen identifies one send of an upload. A newer GET retires the previous send.
	Gen int64 `json:"-"`
}

type SearchHit struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Hash   string `json:"hash"`
	PeerID string `json:"peer_id"`
	Local  bool   `json:"local,omitempty"`
	Seen   bool   `json:"seen,omitempty"` // copied from a recent server index, not a live offer
	Path   string `json:"path,omitempty"` // only set for a file indexed on this computer
}

type ChatMsg struct {
	From           string              `json:"from"`
	Name           string              `json:"name,omitempty"` // nickname at send time; wall readers keep it offline
	Text           string              `json:"text"`
	TS             int64               `json:"ts"`
	PM             bool                `json:"pm"`
	Peer           string              `json:"peer,omitempty"`
	Reported       bool                `json:"reported,omitempty"`
	Reports        int                 `json:"reports,omitempty"`
	Reactions      map[string][]string `json:"reactions,omitempty"` // emoji shortcode -> peer ids
	Pending        bool                `json:"pending,omitempty"`   // shown locally, not yet in the server chain
	Rec            string              `json:"rec,omitempty"`       // server record hash, when this post was appended
	DeliveryID     string              `json:"delivery_id,omitempty"`
	DeliveryStatus string              `json:"delivery_status,omitempty"`
}

type PeerView struct {
	PeerID   string `json:"peer_id"`
	Endpoint string `json:"endpoint"`
	Name     string `json:"name,omitempty"`
	LastSeen int64  `json:"last_seen"`
}

// NewClient creates a client with a fresh identity and default config.
func NewClient() (*Client, error) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		return nil, err
	}
	return &Client{
		identity: id,
		config: Config{
			ServerURL:   "http://localhost:8080",
			Communities: []CommunityConfig{},
			SharedDirs:  []SharedDir{},
			DownloadDir: defaultDownloadDir(),
			ListenAddr:  "0.0.0.0:0",
			RecentPeers: make(map[string]string),
			MaxFileSize: 50 * 1024 * 1024,
			Language:    "fr_FR",
			GitRemote:   defaultGitRemote,
		},
		peers:          make(map[string][]PeerView),
		conns:          make(map[string]*session.SecureConn),
		dialing:        make(map[string]bool),
		relayMode:      make(map[string]bool),
		muted:          make(map[string]bool),
		chat:           make(map[string][]ChatMsg),
		wall:           make(map[string][]ChatMsg),
		fileIdx:        make(map[string]files.FileMeta),
		trigramIdx:     make(map[string][]string),
		downloads:      make(map[string]*Download),
		uploads:        make(map[string]*Download),
		searchResults:  make(map[string][]SearchHit),
		searchSeen:     make(map[string]time.Time),
		wallLoading:    make(map[string]bool),
		wallSum:        make(map[string][32]byte),
		creatorOf:      make(map[string]bool),
		filterWords:    true,
		peerScores:     make(map[string]int64),
		gitAutoWake:    make(chan struct{}, 1),
		pm:             make(map[string][]ChatMsg),
		seenDeliveries: make(map[string]time.Time),
	}, nil
}

func trigrams(s string) []string {
	s = strings.ToLower(s)
	if len(s) < 3 {
		return []string{s}
	}
	var out []string
	for i := 0; i <= len(s)-3; i++ {
		out = append(out, s[i:i+3])
	}
	return out
}

func (c *Client) updateTrigram(name string) {
	for _, tri := range trigrams(name) {
		c.trigramIdx[tri] = append(c.trigramIdx[tri], name)
	}
}

// saveIndex persists the local file index to disk.
func (c *Client) saveIndex() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	b, err := json.MarshalIndent(c.fileIdx, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(statePath("f2f-index.json"), b, 0600)
}

// loadIndex restores the local file index from disk.
// Returns false if the cache is missing or invalid.
func (c *Client) loadIndex() bool {
	b, err := os.ReadFile(statePath("f2f-index.json"))
	if err != nil {
		return false
	}
	var idx map[string]files.FileMeta
	if err := json.Unmarshal(b, &idx); err != nil {
		return false
	}
	// A cache written before this filter can still name a secret file.
	// Drop those rows and rewrite the cache. The log keeps only the count.
	dropped := 0
	for name, meta := range idx {
		if files.SensitiveMeta(name, meta) {
			delete(idx, name)
			dropped++
		}
	}
	c.mu.Lock()
	c.fileIdx = idx
	if len(idx) >= trigramThreshold {
		c.trigramIdx = make(map[string][]string)
		for name := range idx {
			c.updateTrigram(name)
		}
	}
	c.mu.Unlock()
	if dropped > 0 {
		log.Printf("local index: dropped %d sensitive name(s)", dropped)
		if err := c.saveIndex(); err != nil {
			log.Printf("save index: %v", err)
		}
	}
	log.Printf("loaded %d files from local index cache", len(idx))
	return true
}

// beginIndex marks that an index pass is running.
// The clock starts only for the first overlapping pass.
func (c *Client) beginIndex() {
	c.mu.Lock()
	if c.indexJobs == 0 {
		c.indexStarted = time.Now()
	}
	c.indexJobs++
	c.mu.Unlock()
}

// endIndex marks that one index pass has finished.
func (c *Client) endIndex() {
	c.mu.Lock()
	if c.indexJobs > 0 {
		c.indexJobs--
	}
	c.mu.Unlock()
}

// indexStop reports whether the user asked indexing to wait.
func (c *Client) indexStop() bool {
	return c.indexPaused.Load()
}

// setIndexPaused remembers the pause and stops the walk on the next file.
// Resuming runs an incremental pass, which keeps the index already on disk.
func (c *Client) setIndexPaused(on bool) {
	c.indexPaused.Store(on)
	c.mu.Lock()
	c.config.IndexPaused = on
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		log.Printf("save config: %v", err)
	}
	if on {
		log.Println("index paused")
		return
	}
	log.Println("index resumed")
	go c.reindexIncremental()
}

// reindexIncremental updates the index only for new, modified, or deleted files.
func (c *Client) reindexIncremental() {
	if c.indexStop() {
		return
	}
	c.beginIndex()
	defer c.endIndex()
	c.mu.RLock()
	dirs := append([]SharedDir(nil), c.config.SharedDirs...)
	old := make(map[string]files.FileMeta, len(c.fileIdx))
	for k, v := range c.fileIdx {
		old[k] = v
	}
	c.mu.RUnlock()

	seen := make(map[string]bool)
	changed := false
	paused := false
	skipped := 0

	for _, sd := range dirs {
		if c.indexStop() {
			paused = true
			break
		}
		err := filepath.Walk(sd.Path, func(path string, info os.FileInfo, err error) error {
			if c.indexStop() {
				return files.ErrPaused
			}
			if err != nil || info == nil || info.IsDir() {
				if info != nil && info.IsDir() {
					if strings.HasPrefix(info.Name(), ".") && path != sd.Path {
						return filepath.SkipDir
					}
					// Not marked seen, so the cleanup below deletes a stale row.
					// SkipDir also avoids opening the files inside.
					if skipDir, _ := files.IndexSkip(sd.Path, path, info); skipDir {
						skipped++
						return filepath.SkipDir
					}
				}
				return nil
			}
			if strings.HasPrefix(info.Name(), ".") {
				return nil
			}
			if _, skipFile := files.IndexSkip(sd.Path, path, info); skipFile {
				skipped++
				return nil
			}
			rel, _ := filepath.Rel(sd.Path, path)
			seen[rel] = true
			prev, exists := old[rel]
			if exists && prev.Size == info.Size() && prev.Mtime == info.ModTime().Unix() {
				return nil
			}
			// hash the single file
			f, err := os.Open(path)
			if err != nil {
				return nil
			}
			h := sha256.New()
			io.Copy(h, f)
			f.Close()
			m := files.FileMeta{
				Name:      rel,
				Size:      info.Size(),
				Mtime:     info.ModTime().Unix(),
				Hash:      hex.EncodeToString(h.Sum(nil)),
				Path:      path,
				Community: sd.Community,
			}
			c.mu.Lock()
			c.fileIdx[rel] = m
			c.updateTrigram(rel)
			c.mu.Unlock()
			changed = true
			return nil
		})
		if errors.Is(err, files.ErrPaused) {
			paused = true
			break
		}
	}

	if paused {
		if changed {
			c.saveIndex()
		}
		if skipped > 0 {
			log.Printf("index skipped %d sensitive path(s)", skipped)
		}
		log.Println("index paused")
		return
	}

	c.mu.Lock()
	for name := range c.fileIdx {
		if !seen[name] {
			delete(c.fileIdx, name)
			changed = true
		}
	}
	c.mu.Unlock()

	if changed {
		log.Println("incremental index update")
		c.saveIndex()
	}
	if skipped > 0 {
		log.Printf("index skipped %d sensitive path(s)", skipped)
	}
}

// reindex rebuilds the local file index from the shared directories.
// A pause keeps the previous index: the new scan is discarded until it finishes.
func (c *Client) reindex() {
	if c.indexStop() {
		return
	}
	c.beginIndex()
	defer c.endIndex()
	c.mu.RLock()
	dirs := append([]SharedDir(nil), c.config.SharedDirs...)
	c.mu.RUnlock()

	if len(dirs) == 0 {
		c.mu.Lock()
		c.fileIdx = make(map[string]files.FileMeta)
		c.trigramIdx = make(map[string][]string)
		c.mu.Unlock()
		c.saveIndex()
		return
	}

	type result struct {
		metas   []files.FileMeta
		err     error
		path    string
		comm    string
		skipped int
	}
	jobs := make(chan SharedDir, len(dirs))
	results := make(chan result, len(dirs))

	workers := runtime.NumCPU()
	if workers < 2 {
		workers = 2
	}
	if workers > 8 {
		workers = 8
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for sd := range jobs {
				metas, skipped, err := files.IndexDirSkipped(sd.Path, c.indexStop)
				results <- result{metas, err, sd.Path, sd.Community, skipped}
			}
		}()
	}

	for _, sd := range dirs {
		jobs <- sd
	}
	close(jobs)
	wg.Wait()
	close(results)

	next := make(map[string]files.FileMeta)
	paused := false
	skipped := 0
	for r := range results {
		skipped += r.skipped
		if errors.Is(r.err, files.ErrPaused) {
			paused = true
			continue
		}
		if r.err != nil {
			log.Printf("index %s: %v", r.path, r.err)
			continue
		}
		for _, m := range r.metas {
			if files.SensitiveMeta(m.Name, m) {
				continue
			}
			m.Community = r.comm
			next[m.Name] = m
		}
		log.Printf("indexed %d files from %s (community=%s)", len(r.metas), r.path, r.comm)
	}
	if skipped > 0 {
		log.Printf("index skipped %d sensitive path(s)", skipped)
	}
	if paused {
		log.Println("index paused")
		return
	}
	c.mu.Lock()
	c.fileIdx = next
	c.trigramIdx = make(map[string][]string)
	for name := range next {
		c.updateTrigram(name)
	}
	c.mu.Unlock()
	c.saveIndex()
}

// dataDir is where communities, shares, the peer key, and the local index live.
// The executable directory is not used: go run replaces that binary on every
// start, and the previous file disappears with it.
func dataDir() (string, error) {
	if v := strings.TrimSpace(os.Getenv("F2F_CLIENT_DIR")); v != "" {
		if err := os.MkdirAll(v, 0700); err != nil {
			return "", err
		}
		return v, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "f2f")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

// statePath returns name inside the stable client directory.
func statePath(name string) string {
	dir, err := dataDir()
	if err != nil {
		log.Printf("client data dir: %v", err)
		return name
	}
	return filepath.Join(dir, name)
}

// ephemeralDir reports a directory that will not exist on the next process start.
func ephemeralDir(dir string) bool {
	s := filepath.ToSlash(dir)
	return strings.Contains(s, "/go-build") || strings.Contains(s, "/go-cache/")
}

// saveConfig persists the current configuration in the user config directory.
// The caller must not hold c.mu. When the lock is already held, use writeConfig.
func (c *Client) saveConfig() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.writeConfig()
}

// writeConfig writes c.config without taking c.mu.
// The caller must hold c.mu (read or write). The peer key is stored with the
// communities so a restart is still the same member.
func (c *Client) writeConfig() error {
	cfg := c.config
	if c.identity != nil {
		cfg.PeerID = c.identity.ID
		cfg.PrivateKey = hex.EncodeToString(c.identity.PrivateKey)
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(statePath("f2f-config.json"), b, 0600)
}

// loadConfig restores communities, shares, and the peer key.
// A missing file is not an error for the caller: the first run creates it later.
func (c *Client) loadConfig() error {
	dir, err := dataDir()
	if err != nil {
		return err
	}
	adoptLegacy(dir)
	path := filepath.Join(dir, "f2f-config.json")
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			log.Printf("pas encore de configuration, elle sera créée dans %s", path)
		}
		return err
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	for i := range cfg.Communities {
		cfg.Communities[i].ID = protocol.CommunityID(cfg.Communities[i].Name, cfg.Communities[i].Secret)
	}
	if cfg.RecentPeers == nil {
		cfg.RecentPeers = make(map[string]string)
	}
	cfg.GitRemote = gitRemoteOrDefault(cfg.GitRemote)
	// -1 in a hand-edited file means unlimited, the same as an empty value.
	// A value above the settings ceiling is cut so the limiter can be built.
	if cfg.UploadMBps < 0 {
		cfg.UploadMBps = 0
	} else if cfg.UploadMBps > maxUploadMBps {
		cfg.UploadMBps = maxUploadMBps
	}
	if clean, err := cleanDownloadDir(cfg.DownloadDir); err == nil {
		cfg.DownloadDir = clean
	} else {
		cfg.DownloadDir = defaultDownloadDir()
	}
	var restored *protocol.PeerIdentity
	if cfg.PrivateKey != "" {
		raw, decErr := hex.DecodeString(cfg.PrivateKey)
		if decErr != nil {
			log.Printf("clé du pair illisible, une nouvelle identité sera enregistrée")
		} else if id, idErr := identityFromPrivate(raw); idErr != nil {
			log.Printf("clé du pair refusée: %v", idErr)
		} else {
			restored = id
		}
	}
	c.mu.Lock()
	c.config = cfg
	if restored != nil {
		c.identity = restored
	}
	c.mu.Unlock()
	c.indexPaused.Store(cfg.IndexPaused)
	if restored == nil {
		if err := c.saveConfig(); err != nil {
			log.Printf("save config: %v", err)
		}
	}
	log.Printf("configuration %s : %d communauté(s), %d partage(s)", path, len(cfg.Communities), len(cfg.SharedDirs))
	return nil
}

// configBanner opens and closes the startup configuration block.
// The closing line is the same width, so the block stays visible among the other logs.
const configBanner = "================ configuration ================"

// logStartupConfig prints the settings this process will use, between two rules.
// Community secrets, the private key, the UI token, workflow tokens, and the avatar image are left out.
func (c *Client) logStartupConfig() {
	c.mu.RLock()
	cfg := c.config
	comms := append([]CommunityConfig(nil), cfg.Communities...)
	dirs := append([]SharedDir(nil), cfg.SharedDirs...)
	peer := ""
	if c.identity != nil {
		peer = c.identity.ID
	}
	c.mu.RUnlock()

	dir, err := dataDir()
	if err != nil {
		dir = "?"
	}
	lang := cfg.Language
	if lang == "" {
		lang = "fr_FR"
	}
	template := cfg.TemplateID
	if template == "" {
		template = "light"
	}
	nick := cfg.Nickname
	if nick == "" {
		nick = "none"
	}
	avatar := "none"
	if cfg.Avatar != "" {
		avatar = "set"
	}
	poll := cfg.IndexPollSeconds
	if poll <= 0 {
		poll = int(indexPollInterval / time.Second)
	}
	index := "running"
	if cfg.IndexPaused {
		index = "paused"
	}
	branch := cfg.GitBranch
	if branch == "" {
		branch = "main"
	}
	auto := "off"
	if cfg.GitAutoCheck {
		auto = "on"
	}
	shareDL := "off"
	if cfg.ShareDownloads {
		shareDL = "on"
	}

	log.Println(configBanner)
	log.Printf("[config] data dir %s", dir)
	log.Printf("[config] server %s", cfg.ServerURL)
	log.Printf("[config] listen %s", cfg.ListenAddr)
	log.Printf("[config] peer %s", peer)
	log.Printf("[config] language %s", lang)
	log.Printf("[config] template %s", template)
	log.Printf("[config] nickname %s", nick)
	log.Printf("[config] avatar %s", avatar)
	log.Printf("[config] communities %d", len(comms))
	for _, comm := range comms {
		if comm.ID == "" {
			log.Printf("[config] community %s", comm.Name)
			continue
		}
		id := comm.ID
		if len(id) > 8 {
			id = id[:8]
		}
		log.Printf("[config] community %s (%s)", comm.Name, id)
	}
	hookN := 0
	for _, token := range cfg.HookTokens {
		if token != "" {
			hookN++
		}
	}
	log.Printf("[config] workflow hooks %d", hookN)
	log.Printf("[config] shared directories %d", len(dirs))
	for _, sd := range dirs {
		scope := sd.Community
		if scope == "" {
			scope = "all communities"
		}
		log.Printf("[config] share %s (%s)", sd.Path, scope)
	}
	log.Printf("[config] downloads %s", cfg.DownloadDir)
	log.Printf("[config] share downloads %s", shareDL)
	log.Printf("[config] max file size %s", formatByteSize(cfg.MaxFileSize))
	log.Printf("[config] rate limit global %s", formatRate(cfg.RateLimitGlobal))
	log.Printf("[config] rate limit per peer %s", formatRate(cfg.RateLimitPerPeer))
	log.Printf("[config] upload rate %s", formatRate(uploadBytesPerSecond(cfg)))
	log.Printf("[config] index poll %ds", poll)
	log.Printf("[config] index %s", index)
	log.Printf("[config] git %s branch %s auto %s", cfg.GitRemote, branch, auto)
	log.Println(strings.Repeat("=", len(configBanner)))
}

// formatByteSize renders a configured size in GiB, MiB, KiB, or bytes.
func formatByteSize(n int64) string {
	if n <= 0 {
		return "none"
	}
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case n%gib == 0:
		return fmt.Sprintf("%d GiB", n/gib)
	case n%mib == 0:
		return fmt.Sprintf("%d MiB", n/mib)
	case n%kib == 0:
		return fmt.Sprintf("%d KiB", n/kib)
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

// formatRate renders a transfer cap. Zero means the limit is not set.
func formatRate(n int64) string {
	if n <= 0 {
		return "off"
	}
	return formatByteSize(n) + "/s"
}

// identityFromPrivate rebuilds the peer identity from a stored Ed25519 private key.
func identityFromPrivate(raw []byte) (*protocol.PeerIdentity, error) {
	if len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("longueur %d", len(raw))
	}
	priv := ed25519.PrivateKey(append([]byte(nil), raw...))
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("clé privée illisible")
	}
	sum := sha256.Sum256(pub)
	return &protocol.PeerIdentity{
		PublicKey:  pub,
		PrivateKey: priv,
		ID:         hex.EncodeToString(sum[:]),
	}, nil
}

// adoptLegacy copies a configuration saved next to a stable binary, in the
// working directory, or beside a leftover go run binary. An empty file is ignored.
func adoptLegacy(dir string) {
	dest := filepath.Join(dir, "f2f-config.json")
	if _, err := os.Stat(dest); err == nil {
		return
	}
	src := newestConfig(legacyCandidates(dest))
	if src == "" {
		return
	}
	adoptFrom(dir, src)
}

// adoptFrom copies one configuration and the index and walls that sit beside it.
func adoptFrom(dir, src string) {
	b, err := os.ReadFile(src)
	if err != nil {
		log.Printf("lecture de %s: %v", src, err)
		return
	}
	dest := filepath.Join(dir, "f2f-config.json")
	if err := os.WriteFile(dest, b, 0600); err != nil {
		log.Printf("reprise de la configuration: %v", err)
		return
	}
	log.Printf("configuration reprise depuis %s", src)
	from := filepath.Dir(src)
	copyIfMissing(filepath.Join(from, "f2f-index.json"), filepath.Join(dir, "f2f-index.json"))
	copyWalls(filepath.Join(from, "walls"), filepath.Join(dir, "walls"))
}

// legacyCandidates lists config files that may hold communities from an older run.
func legacyCandidates(dest string) []string {
	var found []string
	consider := func(p string) {
		if p == "" || p == dest {
			return
		}
		if configHasState(p) {
			found = append(found, p)
		}
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		if !ephemeralDir(exeDir) {
			consider(filepath.Join(exeDir, "f2f-config.json"))
		}
	}
	if abs, err := filepath.Abs("f2f-config.json"); err == nil {
		consider(abs)
	}
	for _, p := range leftoverConfigs() {
		consider(p)
	}
	return found
}

// newestConfig returns the most recently written path.
func newestConfig(paths []string) string {
	var best string
	var bestTime time.Time
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if best == "" || info.ModTime().After(bestTime) {
			best = p
			bestTime = info.ModTime()
		}
	}
	return best
}

// configHasState reports whether the file lists a community or a shared directory.
func configHasState(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var cfg Config
	if json.Unmarshal(b, &cfg) != nil {
		return false
	}
	return len(cfg.Communities) > 0 || len(cfg.SharedDirs) > 0
}

// leftoverConfigs finds f2f-config.json files left next to a go run or go test binary.
func leftoverConfigs() []string {
	patterns := []string{filepath.Join(os.TempDir(), "go-build*")}
	if cache, err := os.UserCacheDir(); err == nil {
		patterns = append(patterns, filepath.Join(cache, "go-build", "*", "*"))
	}
	var out []string
	for _, pattern := range patterns {
		matches, _ := filepath.Glob(pattern)
		for _, m := range matches {
			out = append(out, filepath.Join(m, "b001", "exe", "f2f-config.json"))
			out = append(out, filepath.Join(m, "f2f-config.json"))
		}
	}
	return out
}

// copyIfMissing copies src to dest when dest is not already there.
func copyIfMissing(src, dest string) {
	if _, err := os.Stat(dest); err == nil {
		return
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return
	}
	if err := os.WriteFile(dest, b, 0600); err != nil {
		log.Printf("copie de %s: %v", src, err)
	}
}

// copyWalls copies JSON wall files into dest when dest does not exist yet.
func copyWalls(src, dest string) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return
	}
	if err := os.MkdirAll(dest, 0700); err != nil {
		log.Printf("murs %s: %v", dest, err)
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		copyIfMissing(filepath.Join(src, e.Name()), filepath.Join(dest, e.Name()))
	}
}

// validateSecret rejects a community secret that is too easy to guess.
// It requires 24 characters and a letter. Below 32 characters it also requires a digit.
// Spaces are accepted: a long passphrase is the intended form.
func validateSecret(secret string) error {
	if len([]rune(secret)) < 24 {
		return fmt.Errorf("secret trop court (minimum 24 caractères)")
	}
	var hasLetter, hasDigit bool
	for _, r := range secret {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'):
			hasLetter = true
		case r >= '0' && r <= '9':
			hasDigit = true
		}
	}
	if !hasLetter {
		return fmt.Errorf("le secret doit contenir des lettres")
	}
	if !hasDigit && len([]rune(secret)) < 32 {
		return fmt.Errorf("ajoute des chiffres ou allonge la passphrase (32+ caractères)")
	}
	return nil
}

// solvePoW searches for a nonce that satisfies protocol.VerifyPoW.
// Difficulty protocol.PowDifficulty is millions of hashes: expect several
// seconds, sometimes longer. The loop yields briefly so the process stays responsive.
func solvePoW(challenge string, difficulty int) string {
	var nonce uint64
	for {
		nonce++
		candidate := fmt.Sprintf("%d", nonce)
		if protocol.VerifyPoW(challenge, candidate, difficulty) {
			return candidate
		}
		if nonce%100000 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
}

// fetchCreateChallenge asks the server for a single-use creation puzzle.
func (c *Client) fetchCreateChallenge() (string, error) {
	req, err := http.NewRequest(http.MethodGet, c.config.ServerURL+"/v1/community/challenge", nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("server unreachable: %v", err)
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("server rejected: %s", strings.TrimSpace(string(msg)))
	}
	var out struct {
		Challenge  string `json:"challenge"`
		Difficulty int    `json:"difficulty"`
	}
	if err := json.Unmarshal(msg, &out); err != nil || out.Challenge == "" {
		return "", fmt.Errorf("réponse de défi invalide")
	}
	if out.Difficulty != protocol.PowDifficulty {
		return "", fmt.Errorf("serveur incompatible (preuve de travail %d, ce client attend %d)", out.Difficulty, protocol.PowDifficulty)
	}
	return out.Challenge, nil
}

// addCommunity validates the secret, solves the server's proof-of-work, and registers the community.
func (c *Client) addCommunity(name, secret string) error {
	if err := validateSecret(secret); err != nil {
		return err
	}
	challenge, err := c.fetchCreateChallenge()
	if err != nil {
		return err
	}
	log.Printf("solving PoW for community %s (difficulty %d, this takes several seconds)...", name, protocol.PowDifficulty)
	nonce := solvePoW(challenge, protocol.PowDifficulty)
	log.Printf("PoW solved")
	cid := protocol.CommunityID(name, secret)
	ts := time.Now().Unix()
	sig := c.identity.Sign(cid, c.identity.ID, ts, []byte(name))
	body := map[string]any{
		"name":       name,
		"secret":     secret,
		"peer_id":    c.identity.ID,
		"timestamp":  ts,
		"signature":  base64.StdEncoding.EncodeToString(sig),
		"public_key": base64.StdEncoding.EncodeToString(c.identity.PublicKey),
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", c.config.ServerURL+"/v1/community/create", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-PoW-Challenge", challenge)
	req.Header.Set("X-PoW-Nonce", nonce)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("server unreachable: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server rejected: %s", strings.TrimSpace(string(msg)))
	}
	c.mu.Lock()
	c.config.Communities = append(c.config.Communities, CommunityConfig{
		Name:   name,
		Secret: secret,
		ID:     cid,
	})
	c.mu.Unlock()
	c.saveConfig()
	return nil
}

// leaveCommunity tells the server this peer is dropping the community, then forgets it locally.
// The creator posts a wall notice first, so the role can be taken with /claim and the community is not left silent.
func (c *Client) leaveCommunity(communityID string) error {
	c.mu.RLock()
	lang := c.config.Language
	server := c.config.ServerURL
	var name, secret string
	var found bool
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			name, secret = comm.Name, comm.Secret
			found = true
			break
		}
	}
	c.mu.RUnlock()
	if !found {
		return fmt.Errorf("communauté inconnue")
	}
	role, err := client.GetRole(server, communityID, c.identity)
	if err != nil {
		return fmt.Errorf("serveur injoignable")
	}
	if role == "creator" {
		c.mu.Lock()
		if c.creatorOf == nil {
			c.creatorOf = map[string]bool{}
		}
		c.creatorOf[communityID] = true
		c.mu.Unlock()
		text := i18n.Dict(lang)["creator_left_wall"]
		if err := c.postWall(communityID, text); err != nil {
			return err
		}
		// postWall uploads in the background. Push once more here so the notice
		// is on the server before this client drops the secret.
		c.pushWall(communityID, secret)
	}
	if err := client.Leave(server, communityID, c.identity); err != nil {
		return err
	}
	c.forgetCommunity(communityID, name)
	return nil
}

// forgetCommunity removes a community from this client: config, restricted shares, and local wall.
// A peer connection stays up when that peer is still a member of another joined community.
func (c *Client) forgetCommunity(id, name string) {
	c.mu.Lock()
	kept := make([]CommunityConfig, 0, len(c.config.Communities))
	for _, comm := range c.config.Communities {
		if comm.ID != id {
			kept = append(kept, comm)
		}
	}
	c.config.Communities = kept
	dirs := make([]SharedDir, 0, len(c.config.SharedDirs))
	for _, sd := range c.config.SharedDirs {
		if sd.Community == id || (name != "" && sd.Community == name) {
			continue
		}
		dirs = append(dirs, sd)
	}
	c.config.SharedDirs = dirs
	delete(c.peers, id)
	delete(c.chat, id)
	delete(c.wall, id)
	keptDeliveries := c.chatOutbox[:0]
	for _, delivery := range c.chatOutbox {
		if delivery.CommunityID != id {
			keptDeliveries = append(keptDeliveries, delivery)
		}
	}
	c.chatOutbox = keptDeliveries
	for key := range c.seenDeliveries {
		if strings.HasPrefix(key, id+"|") {
			delete(c.seenDeliveries, key)
		}
	}
	if c.wallLoading != nil {
		delete(c.wallLoading, id)
	}
	delete(c.wallReports, id)
	if c.creatorOf != nil {
		delete(c.creatorOf, id)
	}
	c.moderator = false
	for _, yes := range c.creatorOf {
		if yes {
			c.moderator = true
			break
		}
	}
	c.mu.Unlock()
	if err := c.persistChatOutbox(); err != nil {
		log.Printf("save pending chat messages: %v", err)
	}
	_ = os.Remove(c.wallPath(id))
	if err := c.saveConfig(); err != nil {
		log.Printf("save config: %v", err)
	}
	if !c.indexStop() {
		c.reindex()
		c.pushIndexes()
	}
	log.Printf("left community %s", id[:min(8, len(id))])
}

// transferCommunity gives the creator role to a peer who is online, then posts it on the wall.
func (c *Client) transferCommunity(communityID, target string) error {
	if !validHexID(target) || target == c.identity.ID {
		return fmt.Errorf("pair invalide")
	}
	c.mu.RLock()
	lang := c.config.Language
	server := c.config.ServerURL
	var secret string
	var found bool
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			found = true
			break
		}
	}
	c.mu.RUnlock()
	if !found {
		return fmt.Errorf("communauté inconnue")
	}
	if err := client.Transfer(server, communityID, target, c.identity); err != nil {
		return err
	}
	short := target
	if len(short) > 8 {
		short = short[:8]
	}
	text := strings.ReplaceAll(i18n.Dict(lang)["creator_transferred_wall"], "{peer}", short)
	if err := c.postWall(communityID, text); err != nil {
		log.Printf("wall after transfer: %v", err)
	} else if secret != "" {
		c.pushWall(communityID, secret)
	}
	c.mu.Lock()
	if c.creatorOf == nil {
		c.creatorOf = map[string]bool{}
	}
	delete(c.creatorOf, communityID)
	c.moderator = false
	for _, yes := range c.creatorOf {
		if yes {
			c.moderator = true
			break
		}
	}
	c.mu.Unlock()
	return nil
}

// validHexID accepts the peer identifiers this client shows in the participant list.
func validHexID(id string) bool {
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

// offerBackup (experimental) declares how much space this peer offers for community backups.
func (c *Client) offerBackup(community string, quotaGB int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, o := range c.config.BackupOffers {
		if o.Community == community {
			c.config.BackupOffers[i].QuotaGB = quotaGB
			if err := c.writeConfig(); err != nil {
				log.Printf("save config: %v", err)
			}
			return
		}
	}
	c.config.BackupOffers = append(c.config.BackupOffers, BackupOffer{
		Community: community,
		QuotaGB:   quotaGB,
	})
	if err := c.writeConfig(); err != nil {
		log.Printf("save config: %v", err)
	}
	log.Printf("[experimental] backup offer: %d GB for %s", quotaGB, community)
}

// requestBackup (experimental) marks a directory to be backed up on the community.
// Ordinary shared directories are not eligible.
func (c *Client) requestBackup(path, community string) error {
	// refuse if path is already a shared dir
	for _, sd := range c.config.SharedDirs {
		if sd.Path == path {
			return fmt.Errorf("shared directories cannot be backed up")
		}
	}
	c.mu.Lock()
	c.config.BackupJobs = append(c.config.BackupJobs, BackupJob{
		Path:      path,
		Community: community,
		Status:    "pending",
	})
	c.mu.Unlock()
	c.saveConfig()
	log.Printf("[experimental] backup requested: %s → %s", path, community)
	return nil
}

// addSharedDir shares a directory, optionally limited to one community, and refreshes the index.
// A system tree, the volume root, another account, and the configuration directory
// are refused. The account itself is stored only when confirm is true.
// The stored path is the resolved one, so a later index does not follow a symlink
// back into a refused tree. Folders already present in the config are left as they are.
func (c *Client) addSharedDir(path, community string, confirm bool) error {
	clean, err := classifyShare(path)
	if err != nil && (!errors.Is(err, errShareConfirm) || !confirm) {
		return err
	}
	c.mu.Lock()
	c.config.SharedDirs = append(c.config.SharedDirs, SharedDir{
		Path:      clean,
		Community: community, // empty = all
	})
	if community == "" && sameDir(clean, c.config.DownloadDir) {
		c.config.ShareDownloads = true
	}
	c.mu.Unlock()
	c.saveConfig()
	if c.indexStop() {
		log.Println("index paused, the new folder will be indexed on resume")
		return nil
	}
	c.reindex()
	c.pushIndexes() // push only when a directory is explicitly added
	return nil
}

// removeSharedDir stops sharing a directory and rebuilds the index without it.
// community must match the restriction stored with the directory (empty means all communities).
func (c *Client) removeSharedDir(path, community string) {
	c.mu.Lock()
	kept := make([]SharedDir, 0, len(c.config.SharedDirs))
	for _, sd := range c.config.SharedDirs {
		if sd.Path == path && sd.Community == community {
			continue
		}
		kept = append(kept, sd)
	}
	c.config.SharedDirs = kept
	if community == "" && sameDir(path, c.config.DownloadDir) {
		c.config.ShareDownloads = false
	}
	c.mu.Unlock()
	c.saveConfig()
	if c.indexStop() {
		log.Println("index paused, the share list will be indexed on resume")
		return
	}
	c.reindex()
	c.pushIndexes()
}

// applyRateLimit waits so outgoing file bytes stay within the configured caps.
// The settings cap is shared by every send and is measured in mebibytes per
// second. Zero leaves that cap off; a positive rate_limit_global from the
// configuration file is then used as bytes per second. A per-peer cap, when
// one is set, applies as well. The limiter is rebuilt when the rate changes,
// so a save takes effect on the next chunk. A frame larger than the burst
// cannot wait: the 1 MiB/s floor keeps a 512 KiB chunk inside that burst.
func (c *Client) applyRateLimit(peerID string, n int) {
	if n <= 0 {
		return
	}
	c.mu.Lock()
	bps := uploadBytesPerSecond(c.config)
	if bps <= 0 {
		c.rateGlobal = nil
		c.rateGlobalBps = 0
	} else if c.rateGlobal == nil || c.rateGlobalBps != bps {
		c.rateGlobal = rate.NewLimiter(rate.Limit(bps), limiterBurst(bps))
		c.rateGlobalBps = bps
	}
	if c.config.RateLimitPerPeer > 0 {
		if c.ratePerPeer == nil {
			c.ratePerPeer = map[string]*rate.Limiter{}
		}
		if _, ok := c.ratePerPeer[peerID]; !ok {
			peerBps := c.config.RateLimitPerPeer
			c.ratePerPeer[peerID] = rate.NewLimiter(rate.Limit(peerBps), limiterBurst(peerBps))
		}
	}
	g := c.rateGlobal
	var p *rate.Limiter
	if c.ratePerPeer != nil {
		p = c.ratePerPeer[peerID]
	}
	c.mu.Unlock()
	if g != nil {
		g.WaitN(context.Background(), n)
	}
	if p != nil {
		p.WaitN(context.Background(), n)
	}
}

// writeLimited sends a message after applying rate limits.
func (c *Client) writeLimited(peerID string, sec *session.SecureConn, msg []byte) error {
	c.applyRateLimit(peerID, len(msg))
	return sec.WriteMessage(msg)
}

func (c *Client) startListener() error {
	c.listenMu.Lock()
	defer c.listenMu.Unlock()
	return c.bindPeerListenerLocked()
}

// bindPeerListenerLocked opens the peer listener.
// With no server range, it binds listen_addr as configured.
// With ranges, it keeps a saved port that is still allowed, otherwise it
// tries ports inside the union. The caller holds listenMu.
func (c *Client) bindPeerListenerLocked() error {
	c.mu.RLock()
	addr := c.config.ListenAddr
	ranges := append(protocol.PortRanges(nil), c.clientPorts...)
	c.mu.RUnlock()
	if len(ranges) == 0 {
		return c.listenAndSwapLocked(addr)
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		host = "0.0.0.0"
		portText = "0"
	}
	prefer, _ := strconv.Atoi(portText)
	var last error
	for _, port := range ranges.BindOrder(prefer) {
		last = c.listenAndSwapLocked(net.JoinHostPort(host, strconv.Itoa(port)))
		if last == nil {
			return nil
		}
	}
	if last == nil {
		last = errNoClientPort
	}
	return last
}

// errNoClientPort is returned when the server published ranges and none could be bound.
var errNoClientPort = errors.New("no allowed client port could be bound")

// listenAndSwapLocked binds addr, publishes it, and closes the previous listener.
// The new accept loop starts before the old socket is closed, so a rebind
// does not leave the client without a listener. The caller holds listenMu.
func (c *Client) listenAndSwapLocked(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	c.mu.Lock()
	old := c.ln
	c.ln = ln
	c.config.ListenAddr = ln.Addr().String()
	shown := c.config.ListenAddr
	c.mu.Unlock()
	log.Printf("P2P listener on %s", shown)
	go c.acceptLoop(ln)
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// noteClientPorts stores the ranges from a successful /v1/info.
// An empty list lifts the restriction and leaves the current port in place.
// When the listener is already open and its port is outside the new ranges,
// the client binds another port inside them.
func (c *Client) noteClientPorts(pairs [][]int) {
	ranges := protocol.RangesFromPairs(pairs)
	c.mu.Lock()
	c.clientPorts = ranges
	started := c.ln != nil
	addr := c.config.ListenAddr
	c.mu.Unlock()
	if !started || len(ranges) == 0 {
		return
	}
	_, portText, err := net.SplitHostPort(addr)
	port, convErr := strconv.Atoi(portText)
	if err == nil && convErr == nil && ranges.Contains(port) {
		return
	}
	c.listenMu.Lock()
	defer c.listenMu.Unlock()
	// Another probe may have rebound while this call waited for the lock.
	c.mu.RLock()
	addr = c.config.ListenAddr
	ranges = append(protocol.PortRanges(nil), c.clientPorts...)
	c.mu.RUnlock()
	_, portText, err = net.SplitHostPort(addr)
	port, convErr = strconv.Atoi(portText)
	if err == nil && convErr == nil && ranges.Contains(port) {
		return
	}
	if err := c.bindPeerListenerLocked(); err != nil {
		log.Printf("P2P port outside the server range, rebind failed: %v", err)
	}
}

// fetchClientPorts asks the server for its peer-port ranges before the first bind.
// A server that is down leaves the usual listen_addr behavior in place.
func (c *Client) fetchClientPorts() {
	c.mu.RLock()
	raw := strings.TrimRight(c.config.ServerURL, "/")
	c.mu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw+"/v1/info", nil)
	if err != nil {
		return
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return
	}
	var info struct {
		ClientPorts [][]int `json:"client_ports"`
	}
	if json.NewDecoder(resp.Body).Decode(&info) != nil {
		return
	}
	c.noteClientPorts(info.ClientPorts)
}

// advertisedListenAddr replaces a wildcard listener host with a usable local IPv4 address.
func advertisedListenAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	ip := net.ParseIP(host)
	if ip != nil && !ip.IsUnspecified() {
		return addr
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return addr
	}
	var fallback string
	for _, candidate := range addrs {
		ipNet, ok := candidate.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() || ipNet.IP.To4() == nil {
			continue
		}
		candidateAddr := net.JoinHostPort(ipNet.IP.To4().String(), port)
		if ipNet.IP.IsPrivate() {
			return candidateAddr
		}
		if fallback == "" {
			fallback = candidateAddr
		}
	}
	if fallback != "" {
		return fallback
	}
	return addr
}

func (c *Client) acceptLoop(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			// A rebind closes the previous listener. That exit is expected.
			c.mu.RLock()
			replaced := c.ln != ln
			c.mu.RUnlock()
			if !replaced {
				log.Printf("accept error: %v", err)
			}
			return
		}
		if tc, ok := conn.(*net.TCPConn); ok {
			tc.SetNoDelay(true)
			tc.SetReadBuffer(1 << 20)
			tc.SetWriteBuffer(1 << 20)
		}
		go c.handleIncoming(conn)
	}
}

func (c *Client) handleIncoming(conn net.Conn) {
	defer conn.Close()
	peerID, _, communityID, err := client.HandleHandshake(conn)
	if err != nil {
		log.Printf("handshake failed from %s: %v", conn.RemoteAddr(), err)
		return
	}

	// Find the secret for this community
	c.mu.RLock()
	var secret string
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	c.mu.RUnlock()
	if secret == "" {
		log.Printf("rejected peer %s: unknown community %s", peerID[:8], communityID[:8])
		return
	}

	// Nonce exchange + secure wrap
	localNonce, remoteNonce, err := session.ExchangeNonces(conn)
	if err != nil {
		log.Printf("nonce exchange failed: %v", err)
		return
	}
	key := session.DeriveKey(secret, localNonce, remoteNonce)
	sec, err := session.NewSecureConn(conn, key)
	if err != nil {
		log.Printf("secure conn: %v", err)
		return
	}

	log.Printf("secure P2P established with %s in community %s", peerID[:8], communityID[:8])
	c.mu.Lock()
	c.conns[peerID] = sec
	delete(c.relayMode, peerID)
	if c.linkCommunity == nil {
		c.linkCommunity = map[string]string{}
	}
	c.linkCommunity[peerID] = communityID
	server := c.config.ServerURL
	c.mu.Unlock()
	go c.shareProfileWith(peerID, communityID, sec, server)
	go c.sendPendingChatToPeer(peerID)
	go c.resumePending()
	c.messageLoop(sec, peerID, communityID)
}

func (c *Client) messageLoop(sec *session.SecureConn, remotePeer, communityID string) {
	defer func() {
		sec.Close()
		c.mu.Lock()
		delete(c.conns, remotePeer)
		// An active download must not keep its slot after the peer is gone.
		// Interrupted waits until the peer returns; it does not block the queue.
		for _, dl := range c.downloads {
			if dl != nil && dl.PeerID == remotePeer && dl.Status == "active" {
				dl.Status = "interrupted"
				dl.Speed = 0
			}
		}
		c.mu.Unlock()
		log.Printf("connection to %s closed, will retry via refresh", shortID(remotePeer))
		c.promoteDownloads()
		c.promoteUploads()
	}()
	for {
		msg, err := sec.ReadMessage()
		if err != nil {
			if err != io.EOF {
				log.Printf("read from %s: %v (will reconnect)", remotePeer[:8], err)
			}
			return
		}
		c.handleMessage(remotePeer, communityID, msg)
	}
}

// defaultAvatar is the fixed picture shown for the bot in the chats.
// The white shape is the Font Awesome Free 6.7.2 solid "robot" icon
// (CC BY 4.0, Fonticons, Inc., https://fontawesome.com/license/free),
// drawn into the blue circle. The path is stored here so the avatar
// does not need a connection to fontawesome.com.
// Base64 is required: a percent-encoded SVG turns spaces into "+", and a
// browser does not treat "+" as a space in a data URL, so the picture
// fails and only the round CSS background remains.
func defaultAvatar() string {
	const robot = `M320 0c17.7 0 32 14.3 32 32l0 64 120 0c39.8 0 72 32.2 72 72l0 272c0 39.8-32.2 72-72 72l-304 0c-39.8 0-72-32.2-72-72l0-272c0-39.8 32.2-72 72-72l120 0 0-64c0-17.7 14.3-32 32-32zM208 384c-8.8 0-16 7.2-16 16s7.2 16 16 16l32 0c8.8 0 16-7.2 16-16s-7.2-16-16-16l-32 0zm96 0c-8.8 0-16 7.2-16 16s7.2 16 16 16l32 0c8.8 0 16-7.2 16-16s-7.2-16-16-16l-32 0zm96 0c-8.8 0-16 7.2-16 16s7.2 16 16 16l32 0c8.8 0 16-7.2 16-16s-7.2-16-16-16l-32 0zM264 256a40 40 0 1 0 -80 0 40 40 0 1 0 80 0zm152 40a40 40 0 1 0 0-80 40 40 0 1 0 0 80zM48 224l16 0 0 192-16 0c-26.5 0-48-21.5-48-48l0-96c0-26.5 21.5-48 48-48zm544 0c26.5 0 48 21.5 48 48l0 96c0 26.5-21.5 48-48 48l-16 0 0-192 16 0z`
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><circle cx="32" cy="32" r="32" fill="#4a90d9"/><path fill="#fff" transform="translate(6 11.2) scale(0.08125)" d="` + robot + `"/></svg>`
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
}

// safeAvatarData keeps a data-URL image that can be placed in an img src.
// Anything else is dropped so a stored value cannot break the page.
func safeAvatarData(s string) string {
	if !strings.HasPrefix(s, "data:image/") || len(s) > 300000 || strings.ContainsAny(s, "\"'<>") {
		return ""
	}
	return s
}

// maxSanitizedBytes limits one displayed line. The cut is by bytes.
const maxSanitizedBytes = 2048

// maxLocalWallMessages is how many wall lines this client keeps.
// The server chain is the durable record; this slice is the local view.
const maxLocalWallMessages = 2048

// sanitize drops control characters and cuts a line at maxSanitizedBytes.
func sanitize(text string) string {
	var b strings.Builder
	for _, r := range text {
		if r == '\n' || r == '\r' || r == '\t' || (r >= 32 && r != 127) {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) > maxSanitizedBytes {
		s = s[:maxSanitizedBytes]
	}
	return strings.TrimSpace(s)
}

func (c *Client) handleMessage(from, communityID string, raw []byte) {
	if id, ok := isDeliveryAck(raw); ok {
		c.acknowledgeChatDelivery(from, id)
		return
	}
	if id, payload, ok := deliveryPayload(raw); ok {
		c.acceptChatDelivery(from, communityID, id, payload)
		return
	}
	c.mu.RLock()
	if c.muted[from] {
		c.mu.RUnlock()
		return
	}
	c.mu.RUnlock()
	// Fast path: binary data chunk
	if name, offset, data, eof, ok := files.DecodeBinaryData(raw); ok {
		c.handleBinaryData(from, name, offset, data, eof)
		return
	}
	typ, payload, err := files.Decode(raw)
	if err != nil {
		// fallback to plain chat
		c.handleChat(from, communityID, raw)
		return
	}
	switch typ {
	case "CHAT", "PM":
		c.handleChat(from, communityID, raw)
	case "PROFILE":
		c.handleProfile(from, payload)
	case "WALL":
		c.handleWall(from, communityID, raw)
	case "SEARCH":
		c.handleSearch(from, payload)
	case "SEARCH_RESP":
		c.handleSearchResp(from, payload)
	case "GET":
		c.handleGet(from, payload)
	default:
		log.Printf("unknown msg type %s from %s", typ, from[:8])
	}
}

// handleChat stores an incoming room message or private message.
// Private messages are kept per peer so the private-chat tab can show one thread.
func (c *Client) handleChat(from, communityID string, raw []byte) {
	text := string(raw)
	pm := false
	if len(text) > 3 && text[:3] == "PM " {
		pm = true
		text = text[3:]
	} else if len(text) > 5 && text[:5] == "CHAT " {
		text = text[5:]
	}
	text = c.maskChat(communityID, imageutil.SanitizeMessage(text))
	if strings.TrimSpace(text) == "" {
		return
	}
	c.mu.Lock()
	if pm {
		if c.pm == nil {
			c.pm = map[string][]ChatMsg{}
		}
		c.pm[from] = append(c.pm[from], ChatMsg{
			From: from,
			Peer: from,
			Text: text,
			TS:   time.Now().Unix(),
			PM:   true,
		})
		if len(c.pm[from]) > 200 {
			c.pm[from] = c.pm[from][len(c.pm[from])-200:]
		}
		c.mu.Unlock()
		log.Printf("pm from %s [%s]: %s", from[:8], communityID[:8], briefText(text))
		return
	}
	c.chat[communityID] = append(c.chat[communityID], ChatMsg{
		From: from,
		Text: text,
		TS:   time.Now().Unix(),
		PM:   false,
	})
	// keep last 200 messages for live chat
	if len(c.chat[communityID]) > 200 {
		c.chat[communityID] = c.chat[communityID][len(c.chat[communityID])-200:]
	}
	c.mu.Unlock()
	log.Printf("live from %s [%s]: %s", from[:8], communityID[:8], briefText(text))
}

// briefText keeps a log line readable when the message carries an image.
func briefText(s string) string {
	if i := strings.Index(s, "[[img:"); i >= 0 {
		s = strings.TrimSpace(s[:i])
		if s == "" {
			s = "[image]"
		} else {
			s += " [image]"
		}
	}
	if len(s) > 180 {
		s = s[:180] + "…"
	}
	return s
}

func (c *Client) handleWall(from, communityID string, raw []byte) {
	text := string(raw)
	if len(text) > 5 && text[:5] == "WALL " {
		text = text[5:]
	}
	text = imageutil.SanitizeMessage(text)
	if strings.TrimSpace(text) == "" {
		return
	}
	if author, locked := c.wallAuthorOf(communityID); locked && from != author {
		return
	}
	c.mu.RLock()
	blocked := false
	for _, peer := range c.wallBannedPeers[communityID] {
		if peer == from {
			blocked = true
			break
		}
	}
	c.mu.RUnlock()
	if blocked {
		return
	}
	msg := ChatMsg{
		From:    from,
		Text:    text,
		TS:      time.Now().Unix(),
		PM:      false,
		Pending: true,
	}
	c.mu.Lock()
	c.wall[communityID] = append(c.wall[communityID], msg)
	if len(c.wall[communityID]) > maxLocalWallMessages {
		c.wall[communityID] = c.wall[communityID][len(c.wall[communityID])-maxLocalWallMessages:]
	}
	c.mu.Unlock()
	c.saveWall(communityID)
	// The author is the only client that appends this text. Re-uploading it
	// here would put the receiver's key on someone else's message.
	log.Printf("wall from %s [%s]: %s", from[:8], communityID[:8], briefText(text))
}

// postWall stores a wall message, sends it to connected peers, and pushes the encrypted wall.
func (c *Client) postWall(communityID, text string) error {
	text = imageutil.SanitizeMessage(text)
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("message vide")
	}
	if c.memberWallBlocked(communityID) {
		if c.isWallBanned(communityID) {
			return fmt.Errorf("wall_banned")
		}
		return fmt.Errorf("mur réservé au modérateur")
	}
	wire := []byte("WALL " + text)
	c.mu.RLock()
	conns := make(map[string]*session.SecureConn, len(c.conns))
	for k, v := range c.conns {
		conns[k] = v
	}
	relaySecret := ""
	nick := ""
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			relaySecret = comm.Secret
			break
		}
	}
	nick = c.config.Nickname
	server := c.config.ServerURL
	relayPeers := make([]string, 0, len(c.relayMode))
	for peer, on := range c.relayMode {
		if on {
			relayPeers = append(relayPeers, peer)
		}
	}
	c.mu.RUnlock()

	for peer, sec := range conns {
		if err := sec.WriteMessage(wire); err != nil {
			log.Printf("send wall to %s: %v", peer[:8], err)
		}
	}
	for _, peer := range relayPeers {
		if _, direct := conns[peer]; direct {
			continue
		}
		if err := client.RelayMessage(server, communityID, relaySecret, peer, string(wire), c.identity); err != nil {
			log.Printf("relay wall to %s: %v", peer[:8], err)
		}
	}

	// store locally too. The queue is filled before return so a following
	// synchronous pushWall (leave, transfer) waits for this notice.
	c.mu.Lock()
	msg := wallWireMessage(c.identity.ID, text, nick, time.Now().Unix())
	msg.Pending = true
	c.wall[communityID] = append(c.wall[communityID], msg)
	if len(c.wall[communityID]) > maxLocalWallMessages {
		c.wall[communityID] = c.wall[communityID][len(c.wall[communityID])-maxLocalWallMessages:]
	}
	c.bumpWallRev(communityID)
	plain, _ := json.Marshal(wallWireMessage(msg.From, msg.Text, msg.Name, msg.TS))
	c.enqueueWallJob(communityID, wallJob{Kind: "msg", Plain: plain, Rev: c.wallRev[communityID]})
	c.mu.Unlock()
	c.saveWall(communityID)
	var secret string
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	if secret != "" {
		go c.pushWall(communityID, secret)
	}
	return nil
}

func (c *Client) wallPath(communityID string) string {
	return filepath.Join(statePath("walls"), communityID+".json")
}

// setWallLoading marks a community whose wall is being fetched from the server.
func (c *Client) setWallLoading(communityID string, on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wallLoading == nil {
		c.wallLoading = map[string]bool{}
	}
	if on {
		c.wallLoading[communityID] = true
		return
	}
	delete(c.wallLoading, communityID)
}

// syncWall downloads the wall chain. The loading flag stays set until the
// request finishes, including when the server has nothing stored yet.
// A line is written only when the tip hash differs from the previous copy.
// Pending local posts are flushed first, so a queue left by a refused write
// is tried again after presence. It returns false when the download did not succeed.
func (c *Client) syncWall(communityID, secret string, offset int) bool {
	c.setWallLoading(communityID, true)
	defer c.setWallLoading(communityID, false)
	if secret != "" {
		c.pushWall(communityID, secret)
	}
	url := fmt.Sprintf("%s/v1/wall?community_id=%s&offset=%d&limit=%d", c.config.ServerURL, communityID, offset, wallPageSize)
	resp, err := httpClient.Get(url)
	if err != nil {
		c.noteWallMiss(communityID, offset)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		c.noteWallMiss(communityID, offset)
		return false
	}
	// The chain cap is 48 MiB of ciphertext. Stop past that so a huge body is not buffered.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 52<<20))
	if err != nil {
		c.noteWallMiss(communityID, offset)
		return false
	}
	var out wallDownload
	if json.Unmarshal(body, &out) != nil {
		c.noteWallMiss(communityID, offset)
		return false
	}
	c.absorbWall(communityID, secret, offset, out)
	return true
}

// wallWindow picks the wall messages to show.
// offset 0 keeps the newest page, or the longer run already on screen after an older load.
// A positive offset is how many messages are already shown: one more page is added in front of them.
// hasOlder is true when messages remain before the returned slice.
func wallWindow(all, shown []ChatMsg, offset int) (next []ChatMsg, hasOlder bool) {
	keep := wallPageSize
	switch {
	case offset > 0:
		keep = offset + wallPageSize
	case len(shown) > keep:
		keep = len(shown)
	}
	if keep > len(all) {
		keep = len(all)
	}
	start := len(all) - keep
	return append([]ChatMsg(nil), all[start:]...), start > 0
}

// wallOlderState is the communities whose wall still has messages above the ones shown.
// The caller already holds c.mu. Only the true flags are returned.
func (c *Client) wallOlderState() map[string]bool {
	out := map[string]bool{}
	for id, on := range c.wallHasOlder {
		if on {
			out[id] = true
		}
	}
	return out
}

// reportWallMessage marks a wall message as reported by this member.
// The author of the message cannot report it.
func (c *Client) reportWallMessage(communityID string, ts int64) error {
	c.mu.Lock()
	for i, m := range c.wall[communityID] {
		if m.TS != ts {
			continue
		}
		if m.From == c.identity.ID {
			c.mu.Unlock()
			return fmt.Errorf("tu ne peux pas signaler ton propre message")
		}
		c.wall[communityID][i].Reported = true
		c.wall[communityID][i].Reports++
		c.bumpWallRev(communityID)
		plain, _ := json.Marshal(struct {
			TS int64 `json:"ts"`
		}{ts})
		c.enqueueWallJob(communityID, wallJob{Kind: "report", Plain: plain, Rev: c.wallRev[communityID]})
		break
	}
	c.mu.Unlock()
	c.saveWall(communityID)
	var secret string
	c.mu.RLock()
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	review := c.reviewReported
	c.mu.RUnlock()
	if secret != "" {
		c.pushWall(communityID, secret)
	}
	// The server administrator decides whether a report is re-read.
	// The client only forwards the text, because the wall stored on the server is encrypted.
	if review && secret != "" {
		go c.botReviewReported(communityID, secret, ts)
	}
	return nil
}

func (c *Client) botReviewReported(communityID, secret string, ts int64) {
	c.mu.RLock()
	var text string
	for _, m := range c.wall[communityID] {
		if m.TS == ts {
			text = m.Text
			break
		}
	}
	c.mu.RUnlock()
	if text == "" {
		return
	}
	c.mu.RLock()
	server := c.config.ServerURL
	c.mu.RUnlock()
	action, err := c.askWallReview(server, communityID, wallProse(text), "report")
	if err != nil {
		log.Printf("LLM review failed: %v", err)
		return
	}
	log.Printf("LLM review of reported msg: action=%s", action)
	if action == "censor" || action == "ban" {
		c.deleteWallMessage(communityID, ts)
		log.Printf("bot auto-deleted reported message in %s", communityID[:8])
	}
}

// deleteWallMessage hides one post and publishes a delete record.
// The author can do this for a post that is on screen. The moderator can
// also do it for a reported post that is outside that window. The matching
// report lines leave the local list at once. A later download puts them
// back if the server did not store the delete.
func (c *Client) deleteWallMessage(communityID string, ts int64) error {
	c.mu.Lock()
	moderator := c.creatorOf != nil && c.creatorOf[communityID]
	msgs := c.wall[communityID]
	var kept []ChatMsg
	var drops []string
	removed := false
	for _, m := range msgs {
		if m.TS != ts {
			kept = append(kept, m)
			continue
		}
		removed = true
		// The ciphertext leaves the server only for the author or the moderator.
		// A delete record still hides it on honest clients when there is no hash.
		if m.Rec != "" && (m.From == c.identity.ID || moderator) {
			drops = append(drops, m.Rec)
		}
	}
	if removed || (moderator && ts != 0) {
		c.bumpWallRev(communityID)
		plain, _ := json.Marshal(struct {
			TS int64 `json:"ts"`
		}{ts})
		rev := c.wallRev[communityID]
		if c.enqueueWallJob(communityID, wallJob{Kind: "delete", Plain: plain, Rev: rev}) {
			for _, hash := range drops {
				c.enqueueWallJob(communityID, wallJob{Kind: "drop", Hash: hash, Rev: rev})
			}
			c.omitWallReports(communityID, ts)
		}
	}
	if removed {
		c.wall[communityID] = kept
	}
	c.mu.Unlock()
	c.saveWall(communityID)

	var secret string
	c.mu.RLock()
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	c.mu.RUnlock()
	if secret != "" {
		c.pushWall(communityID, secret)
	}
	return nil
}

// ignoreWallReport publishes a moderator ignore for one message time.
// The post stays. The local report lines leave until the next download.
// A member is refused, and a full queue leaves the lines in place.
func (c *Client) ignoreWallReport(communityID string, ts int64) error {
	c.mu.Lock()
	if c.creatorOf == nil || !c.creatorOf[communityID] || ts == 0 {
		c.mu.Unlock()
		return fmt.Errorf("not moderator")
	}
	plain, _ := json.Marshal(struct {
		TS int64 `json:"ts"`
	}{ts})
	c.bumpWallRev(communityID)
	rev := c.wallRev[communityID]
	queued := c.enqueueWallJob(communityID, wallJob{Kind: "ignore", Plain: plain, Rev: rev})
	if queued {
		c.omitWallReports(communityID, ts)
	}
	c.mu.Unlock()
	if !queued {
		return fmt.Errorf("file d'attente du mur pleine")
	}
	var secret string
	c.mu.RLock()
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	c.mu.RUnlock()
	if secret != "" {
		c.pushWall(communityID, secret)
	}
	return nil
}

// wallConfirmDelay is how long the dot stays amber after an upload before the client reads the server copy back.
// The page polls every 2 seconds, so the amber state has to outlast that first refresh.
const wallConfirmDelay = 2 * time.Second

// saveWall writes one community wall next to the client config so a restart can show it
// before the server answers, and can upload it again if the server copy is missing.
func (c *Client) saveWall(communityID string) {
	c.mu.RLock()
	msgs := append([]ChatMsg(nil), c.wall[communityID]...)
	c.mu.RUnlock()
	if err := os.MkdirAll(statePath("walls"), 0700); err != nil {
		log.Printf("wall dir: %v", err)
		return
	}
	b, err := json.Marshal(msgs)
	if err != nil {
		return
	}
	if err := os.WriteFile(c.wallPath(communityID), b, 0600); err != nil {
		log.Printf("wall save %s: %v", communityID[:min(8, len(communityID))], err)
	}
}

func (c *Client) loadWalls() {
	dir := statePath("walls")
	os.MkdirAll(dir, 0700)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		cid := strings.TrimSuffix(e.Name(), ".json")
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var msgs []ChatMsg
		if json.Unmarshal(b, &msgs) == nil {
			cleanWallMessages(msgs)
			c.mu.Lock()
			c.wall[cid] = msgs
			c.mu.Unlock()
		}
	}
}

// broadcastChat sends a room message to connected peers and keeps a local copy.
func (c *Client) broadcastChat(communityID, text string) error {
	text = c.maskChat(communityID, imageutil.SanitizeMessage(text))
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("message vide")
	}
	wire := "CHAT " + text
	c.mu.RLock()
	peers := make(map[string]bool, len(c.peers[communityID])+len(c.conns))
	for _, peer := range c.peers[communityID] {
		peers[peer.PeerID] = true
	}
	c.mu.RUnlock()
	recipients := make([]string, 0, len(peers))
	for peer := range peers {
		recipients = append(recipients, peer)
	}
	id, err := c.queueChatDeliveries(communityID, wire, recipients)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.chat[communityID] = append(c.chat[communityID], ChatMsg{
		From:           c.identity.ID,
		Text:           text,
		TS:             time.Now().Unix(),
		PM:             false,
		DeliveryID:     id,
		DeliveryStatus: deliveryStatus(id),
	})
	if len(c.chat[communityID]) > 200 {
		c.chat[communityID] = c.chat[communityID][len(c.chat[communityID])-200:]
	}
	c.mu.Unlock()
	for _, peer := range recipients {
		c.sendPendingChatToPeer(peer)
	}
	return nil
}

func (c *Client) sendPrivateFile(peerID, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if c.config.MaxFileSize > 0 && info.Size() > c.config.MaxFileSize {
		return fmt.Errorf("file exceeds your max size limit")
	}
	// offer
	offer := fmt.Sprintf("FILEOFFER %s %d", filepath.Base(path), info.Size())
	return c.sendPM("", peerID, offer)
}

// sendPM delivers a private message and keeps a local copy of it.
// communityID picks the moderator's word-list choice. An empty id follows the server flag.
// A file offer passes an empty id: the offer line is not a chat sentence.
func (c *Client) sendPM(communityID, peerID, text string) error {
	text = c.maskChat(communityID, imageutil.SanitizeMessage(text))
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("message vide")
	}
	wire := []byte("PM " + text)
	c.mu.RLock()
	cid := communityID
	secret := ""
	if cid == "" && len(c.config.Communities) > 0 {
		cid = c.config.Communities[0].ID
	}
	for _, comm := range c.config.Communities {
		if comm.ID == cid {
			secret = comm.Secret
			break
		}
	}
	c.mu.RUnlock()
	if cid == "" || secret == "" {
		return fmt.Errorf("community is unavailable for queued private message")
	}
	id, err := c.queueChatDeliveries(cid, string(wire), []string{peerID})
	if err != nil {
		return err
	}
	c.appendPM(peerID, c.identity.ID, text, id)
	c.sendPendingChatToPeer(peerID)
	return nil
}

// appendPM stores one private message in the thread with peerID.
// from is the author: the local peer, the remote peer, or "bot"; deliveryID is optional for queued sends.
func (c *Client) appendPM(peerID, from, text string, deliveryID ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pm == nil {
		c.pm = map[string][]ChatMsg{}
	}
	msg := ChatMsg{
		From: from,
		Peer: peerID,
		Text: text,
		TS:   time.Now().Unix(),
		PM:   true,
	}
	if len(deliveryID) > 0 && deliveryID[0] != "" {
		msg.DeliveryID = deliveryID[0]
		msg.DeliveryStatus = "pending"
	}
	c.pm[peerID] = append(c.pm[peerID], msg)
	if len(c.pm[peerID]) > 200 {
		c.pm[peerID] = c.pm[peerID][len(c.pm[peerID])-200:]
	}
}

// clearBotChat drops the private thread with the assistant.
// Other private threads, the room, and the wall stay. The messages were only in memory.
func (c *Client) clearBotChat() {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pm, "bot")
}

// clearCommand reports the exact assistant command that empties its own thread.
func clearCommand(msg string) bool {
	return strings.EqualFold(strings.TrimSpace(msg), "/clear")
}

// runPeerActionCommand handles local mute controls and moderator actions sent
// through the bot chat. Targets resolve by peer-ID prefix or by a unique exact
// nickname in the open community; ambiguous targets are rejected.
func (c *Client) runPeerActionCommand(communityID, message string) (string, bool) {
	trimmed := strings.TrimSpace(message)
	parts := strings.Fields(trimmed)
	if len(parts) == 0 {
		return "", false
	}
	action := strings.TrimPrefix(strings.ToLower(parts[0]), "/")
	switch action {
	case "mute", "unmute", "silence", "kick", "ban", "unban", "transfer":
	default:
		return "", false
	}
	c.mu.RLock()
	lang := c.config.Language
	c.mu.RUnlock()
	commandEnd := strings.IndexAny(trimmed, " \t\r\n")
	if commandEnd < 0 || strings.TrimSpace(trimmed[commandEnd:]) == "" {
		return i18n.T(lang, "mod_cmd_usage"), true
	}
	query := strings.TrimSpace(trimmed[commandEnd:])
	c.mu.RLock()
	requiresModerator := action != "mute" && action != "unmute"
	if communityID == "" || (requiresModerator && !c.creatorOf[communityID]) {
		c.mu.RUnlock()
		return i18n.T(lang, "mod_cmd_no_rights"), true
	}
	peers := append([]PeerView(nil), c.peers[communityID]...)
	mutedPeers := make([]string, 0, len(c.muted))
	if action == "unmute" {
		for id, muted := range c.muted {
			if muted {
				mutedPeers = append(mutedPeers, id)
			}
		}
	}
	server := c.config.ServerURL
	self := c.identity.ID
	c.mu.RUnlock()
	var target string
	matched := make(map[string]bool)
	if validHexID(query) {
		prefix := strings.ToLower(query)
		for _, peer := range peers {
			if strings.HasPrefix(strings.ToLower(peer.PeerID), prefix) {
				matched[peer.PeerID] = true
			}
		}
		for _, peerID := range mutedPeers {
			if strings.HasPrefix(strings.ToLower(peerID), prefix) {
				matched[peerID] = true
			}
		}
	}
	if action == "unban" && len(matched) == 0 && validHexID(query) && len(query) >= 8 {
		target = strings.ToLower(query)
	}
	if len(matched) == 0 {
		for _, peer := range peers {
			if peer.Name != "" && strings.EqualFold(strings.TrimSpace(peer.Name), query) {
				matched[peer.PeerID] = true
			}
		}
	}
	if len(matched) > 1 {
		return i18n.T(lang, "mod_cmd_ambiguous"), true
	}
	for id := range matched {
		target = id
	}
	if target == "" {
		return i18n.T(lang, "mod_cmd_not_found"), true
	}
	if target == self {
		return i18n.T(lang, "mod_cmd_self"), true
	}
	if action == "mute" || action == "unmute" {
		c.mu.Lock()
		if requiresModerator && !c.creatorOf[communityID] {
			c.mu.Unlock()
			return i18n.T(lang, "mod_cmd_no_rights"), true
		}
		if c.muted == nil {
			c.muted = make(map[string]bool)
		}
		muted := action == "mute"
		if muted {
			c.muted[target] = true
		} else {
			delete(c.muted, target)
		}
		c.mu.Unlock()
		key := "mod_cmd_unmuted"
		if muted {
			key = "mod_cmd_muted"
		}
		return strings.ReplaceAll(i18n.T(lang, key), "{peer}", target[:min(8, len(target))]), true
	}
	var err error
	if action == "transfer" {
		err = c.transferCommunity(communityID, target)
	} else {
		err = client.Moderate(server, communityID, action, target, c.identity)
	}
	if err != nil {
		return strings.ReplaceAll(i18n.T(lang, "mod_cmd_failed"), "{error}", err.Error()), true
	}
	label := i18n.T(lang, action)
	reply := strings.ReplaceAll(i18n.T(lang, "mod_cmd_applied"), "{action}", label)
	return strings.ReplaceAll(reply, "{peer}", target[:min(8, len(target))]), true
}

func (c *Client) dedupByHash(hits []SearchHit) []SearchHit {
	seen := make(map[string]bool)
	var out []SearchHit
	for _, h := range hits {
		key := h.Hash
		if key == "" {
			key = h.Name
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, h)
	}
	return out
}

// peerResultCount counts files offered live by other members.
// A file indexed on this computer, and a name only copied from a server index,
// are shown beside that list and are not part of this count.
func peerResultCount(hits []SearchHit) int {
	n := 0
	for _, h := range hits {
		if h.Local || h.Seen {
			continue
		}
		n++
	}
	return n
}

// trimSearchResults keeps every local hit, every recently seen name, and the newest live offers.
// Those two lists sit outside the peer budget, so a long offer list cannot push them off.
func trimSearchResults(hits []SearchHit) []SearchHit {
	if peerResultCount(hits) <= maxKeptPeerHits {
		return hits
	}
	kept := make([]SearchHit, 0, len(hits))
	peer := make([]SearchHit, 0, len(hits))
	for _, h := range hits {
		if h.Local || h.Seen {
			kept = append(kept, h)
			continue
		}
		peer = append(peer, h)
	}
	if len(peer) > maxKeptPeerHits {
		peer = peer[len(peer)-maxKeptPeerHits:]
	}
	return append(kept, peer...)
}

func (c *Client) handleSearchResp(from string, payload []byte) {
	var resp files.SearchResp
	if err := json.Unmarshal(payload, &resp); err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.searchQuery == "" || time.Now().After(c.searchUntil) {
		return
	}
	key := "latest"
	kept := 0
	for _, f := range resp.Files {
		if kept >= maxSearchHits {
			break
		}
		if !peerHitOK(f, c.searchQuery, c.searchKind, c.config.MaxFileSize) {
			continue
		}
		c.searchResults[key] = append(c.searchResults[key], SearchHit{
			Name:   f.Name,
			Size:   f.Size,
			Hash:   f.Hash,
			PeerID: from,
		})
		kept++
	}
	c.searchResults[key] = trimSearchResults(c.searchResults[key])
	if kept > 0 {
		c.searchStatus = "ok"
	}
	log.Printf("search results from %s: %d kept", from[:min(8, len(from))], kept)
}

// revealLocation opens the folder that contains a shared file.
// The path must already be in this client's index; any other path is refused.
func (c *Client) revealLocation(path string) error {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "" || clean == "." {
		return fmt.Errorf("chemin refusé")
	}
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	c.mu.RLock()
	var match string
	for _, m := range c.fileIdx {
		if m.Path == "" {
			continue
		}
		indexed := filepath.Clean(m.Path)
		if abs, err := filepath.Abs(indexed); err == nil {
			indexed = abs
		}
		if indexed == clean {
			match = clean
			break
		}
	}
	c.mu.RUnlock()
	if match == "" {
		return fmt.Errorf("ce fichier n'est pas dans un dossier partagé")
	}
	if _, err := os.Stat(match); err != nil {
		return fmt.Errorf("fichier introuvable")
	}
	return openInFileManager(match)
}

// openInFileManager shows the folder of file without opening the file itself.
func openInFileManager(file string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", "/select,"+file)
	case "darwin":
		cmd = exec.Command("open", "-R", file)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(file))
	}
	return cmd.Start()
}

// revealDownloadedFolder opens the configured folder for a completed local download.
func (c *Client) revealDownloadedFolder(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || filepath.Base(name) != name {
		return fmt.Errorf("nom de fichier refusé")
	}
	c.mu.RLock()
	completed := false
	for _, download := range c.downloads {
		if download.Name == name && download.Status == "done" {
			completed = true
			break
		}
	}
	dir := c.config.DownloadDir
	c.mu.RUnlock()
	if !completed {
		return fmt.Errorf("ce téléchargement n'est pas terminé")
	}
	if strings.TrimSpace(dir) == "" {
		dir = defaultDownloadDir()
	}
	file := filepath.Join(dir, name)
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("fichier téléchargé introuvable")
	}
	return openDownloadFolder(dir)
}

// openDownloadFolder asks the platform's file manager to show a directory.
func openDownloadFolder(dir string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	return cmd.Start()
}

// startDownload queues one incoming file.
// A free slot and a direct connection start it; otherwise it waits.
// The bool is false when the name is refused or the waiting list is full.
func (c *Client) startDownload(peerID, name string, total int64) bool {
	if !validHexID(peerID) || !acceptTransferName(name) || total < 0 {
		return false
	}
	return c.enqueueDownload(peerID, name, total, -1, 0)
}

func (c *Client) scoreOf(peerID string) int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if s, ok := c.peerScores[peerID]; ok {
		return s
	}
	return 0 // unknown = neutral
}

func (c *Client) sortPeersByScore(peers []string) []string {
	type ps struct {
		id    string
		score int64
	}
	var list []ps
	for _, id := range peers {
		list = append(list, ps{id, c.scoreOf(id)})
	}
	// simple bubble for small lists
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[j].score > list[i].score {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
	out := make([]string, len(list))
	for i, p := range list {
		out[i] = p.id
	}
	return out
}

// startMultiDownload queues one range per peer.
// Each range uses one download slot. Peers past the limit wait.
// The bool is false when nothing was queued or the waiting list refused a range.
func (c *Client) startMultiDownload(name string, total int64, peers []string) bool {
	if !acceptTransferName(name) || total < 0 || len(peers) == 0 {
		return false
	}
	peers = c.sortPeersByScore(peers)
	chunk := total / int64(len(peers))
	if chunk < 1 {
		chunk = total
	}
	accepted := false
	refused := false
	for i, peerID := range peers {
		if !validHexID(peerID) {
			refused = true
			continue
		}
		start := int64(i) * chunk
		length := chunk
		if i == len(peers)-1 {
			length = total - start
		}
		if length <= 0 {
			continue
		}
		if c.enqueueDownload(peerID, name, total, start, start+length) {
			accepted = true
			log.Printf("multi-source queued: %s [%d-%d] from %s", name, start, start+length, shortID(peerID))
		} else {
			refused = true
		}
	}
	return accepted && !refused
}

// searchQueryMin and searchQueryMax bound every search, local or from a peer.
// An empty query used to return the whole library.
// searchInterval spaces those searches. trigramThreshold is the library size
// at which name search switches to the trigram index.
const (
	searchQueryMin     = 2
	searchQueryMax     = 64
	maxSearchHits      = 256
	maxDownloadSources = 8
	searchInterval     = 4 * time.Second
	trigramThreshold   = 20480
	// minPeerHitsBeforeSlow is how many files other members must already
	// have offered before slower peers are left unasked. A file on this
	// computer is shown, but it is not one of these results.
	minPeerHitsBeforeSlow = 5
	// maxKeptPeerHits is how many offers from other members stay on screen.
	// Local files stay beside them and are not part of this budget.
	maxKeptPeerHits = 500
)

// acceptSearchQuery keeps a short trimmed query.
// Fewer than two runes, more than 64, or a control character is refused.
func acceptSearchQuery(q string) (string, bool) {
	q = strings.TrimSpace(q)
	n := utf8.RuneCountInString(q)
	if n < searchQueryMin || n > searchQueryMax {
		return "", false
	}
	for _, r := range q {
		if r < 32 || r == 127 {
			return "", false
		}
	}
	return q, true
}

// acceptSearchKind keeps a known file-type filter.
// An empty value means every type. Anything else is refused.
func acceptSearchKind(k string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "", "all":
		return "", true
	case "image", "audio", "video", "doc", "archive":
		return strings.ToLower(strings.TrimSpace(k)), true
	default:
		return "", false
	}
}

// fileKind maps a file name to a search filter, or "other" when it has no known extension.
func fileKind(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp":
		return "image"
	case ".mp3", ".flac", ".ogg", ".wav", ".m4a", ".aac", ".opus":
		return "audio"
	case ".mp4", ".mkv", ".avi", ".webm", ".mov":
		return "video"
	case ".pdf", ".doc", ".docx", ".odt", ".txt", ".md", ".rtf", ".epub":
		return "doc"
	case ".zip", ".tar", ".gz", ".tgz", ".7z", ".rar":
		return "archive"
	default:
		return "other"
	}
}

// peerHitOK reports whether a result offered by another member is safe to show.
// The name must match the query the user just sent, the chosen type, and stay a modest path.
func peerHitOK(f files.FileMeta, query, kind string, maxSize int64) bool {
	if f.Name == "" || len(f.Name) > 512 || strings.ContainsRune(f.Name, '\n') {
		return false
	}
	// An older client may still offer a name this filter now refuses.
	if files.SensitiveMeta(f.Name, f) {
		return false
	}
	if f.Size < 0 {
		return false
	}
	if maxSize <= 0 {
		maxSize = 50 * 1024 * 1024
	}
	if f.Size > maxSize {
		return false
	}
	if kind != "" && fileKind(f.Name) != kind {
		return false
	}
	return containsFold(f.Name, query)
}

// allowPeerSearch lets one member ask at most once every four seconds.
func (c *Client) allowPeerSearch(from string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.searchSeen == nil {
		c.searchSeen = make(map[string]time.Time)
	}
	if t, ok := c.searchSeen[from]; ok && time.Since(t) < searchInterval {
		return false
	}
	c.searchSeen[from] = time.Now()
	return true
}

// searchLocal returns files matching the query and, when set, the type filter.
// Uses the trigram index only when the library exceeds the threshold.
// A blank query matches nothing: answering it would publish the whole library.
func (c *Client) searchLocal(query, kind string) []files.FileMeta {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if strings.TrimSpace(query) == "" {
		return nil
	}
	// Use inverted index only for large libraries.
	if len(c.fileIdx) < trigramThreshold {
		var matches []files.FileMeta
		for name, meta := range c.fileIdx {
			if files.SensitiveMeta(name, meta) {
				continue
			}
			if containsFold(name, query) && (kind == "" || fileKind(name) == kind) {
				matches = append(matches, meta)
			}
		}
		return matches
	}
	// trigram intersection for large libraries
	tris := trigrams(query)
	if len(tris) == 0 {
		return nil
	}
	counts := make(map[string]int)
	for _, tri := range tris {
		for _, name := range c.trigramIdx[tri] {
			counts[name]++
		}
	}
	var matches []files.FileMeta
	need := len(tris)
	for name, n := range counts {
		if n >= need && containsFold(name, query) && (kind == "" || fileKind(name) == kind) {
			if m, ok := c.fileIdx[name]; ok && !files.SensitiveMeta(name, m) {
				matches = append(matches, m)
			}
		}
	}
	return matches
}

func (c *Client) handleSearch(from string, payload []byte) {
	var req files.SearchReq
	if err := json.Unmarshal(payload, &req); err != nil {
		return
	}
	if !c.allowPeerSearch(from) {
		return
	}
	q, ok := acceptSearchQuery(req.Query)
	if !ok {
		log.Printf("search from %s rejected", from[:min(8, len(from))])
		return
	}
	kind, kok := acceptSearchKind(req.Kind)
	if !kok {
		log.Printf("search from %s rejected: type", from[:min(8, len(from))])
		return
	}
	matches := c.searchLocal(q, kind)
	if len(matches) > maxSearchHits {
		matches = matches[:maxSearchHits]
	}
	for i := range matches {
		matches[i].Path = "" // the peer does not need this computer's folders
	}
	resp := files.SearchResp{Files: matches}
	b, err := files.Encode("SEARCH_RESP", resp)
	if err != nil {
		return
	}
	c.mu.RLock()
	sec, live := c.conns[from]
	c.mu.RUnlock()
	if live {
		sec.WriteMessage(b)
	}
}

// handleGet queues a file another member asked for.
// The bytes leave in runUpload when an upload slot is free, so this read loop stays short.
func (c *Client) handleGet(from string, payload []byte) {
	var req files.GetReq
	if err := json.Unmarshal(payload, &req); err != nil {
		return
	}
	if !acceptTransferName(req.Name) || req.Offset < 0 || req.Length < 0 {
		return
	}
	c.mu.RLock()
	meta, ok := c.fileIdx[req.Name]
	c.mu.RUnlock()
	if !ok {
		return
	}
	// A row left over from an older index must not be sent.
	if files.SensitiveMeta(req.Name, meta) {
		return
	}
	if c.admitUpload(from, req.Name, meta.Path, req.Offset, req.Length, meta.Size) {
		go c.runUpload(from, req.Name)
	}
}

// noteUpload records progress of a file this peer is already sending.
// A missing row is ignored: creating one here would bypass the upload limit.
// gen must match the row, so a send retired by a newer GET cannot mark it done or failed.
func (c *Client) noteUpload(peerID, name string, offset, total int64, status string, justWrote int, gen int64) {
	key := peerID + "|" + name
	now := time.Now().Unix()
	c.mu.Lock()
	defer c.mu.Unlock()
	up := c.uploads[key]
	if up == nil || up.Status != "active" || up.Gen != gen {
		return
	}
	up.Offset = offset
	if total > 0 {
		up.Total = total
	}
	up.Status = status
	if justWrote > 0 {
		if up.LastData > 0 {
			dt := now - up.LastData
			if dt > 0 {
				up.Speed = int64(justWrote) / dt
			}
		}
		up.LastData = now
	}
}

// handleBinaryData writes one block of a download this client asked for.
// A deleted or paused row is left alone, so a late block cannot recreate it or finish it.
// A block that does not continue at the current offset is ignored: it belongs to the
// stream that was paused, and the resumed request fills from the bytes already kept.
func (c *Client) handleBinaryData(from, name string, offset int64, data []byte, eof bool) {
	key := from + "|" + name
	c.mu.Lock()
	dl := c.downloads[key]
	if dl == nil || dl.Status != "active" || (len(data) > 0 && offset != dl.Offset) {
		c.mu.Unlock()
		return
	}
	path := dl.Path
	expect := dl.Offset
	c.mu.Unlock()

	if len(data) > 0 {
		if err := writeDownloadChunk(path, offset, data); err != nil {
			return
		}
		now := time.Now().Unix()
		c.mu.Lock()
		dl = c.downloads[key]
		if dl == nil {
			c.mu.Unlock()
			if strings.HasSuffix(path, ".part") {
				os.Remove(path)
			}
			return
		}
		if dl.Status != "active" || dl.Offset != expect {
			c.mu.Unlock()
			return
		}
		dl.Offset = offset + int64(len(data))
		if dl.LastData > 0 {
			dt := now - dl.LastData
			if dt > 0 {
				dl.Speed = int64(len(data)) / dt
			}
		}
		dl.LastData = now
		if dl.Speed > 0 {
			prev := c.peerScores[from]
			if prev == 0 {
				c.peerScores[from] = dl.Speed
			} else {
				c.peerScores[from] = (prev*3 + dl.Speed) / 4
			}
		}
		c.mu.Unlock()
	}
	if !eof {
		return
	}
	c.mu.Lock()
	dl = c.downloads[key]
	// The end frame must land on the next byte we still need. An earlier stream
	// can finish past a hole left by a pause; that end does not close the file.
	end := offset
	if len(data) > 0 {
		end = offset + int64(len(data))
	}
	if dl == nil || dl.Status != "active" || dl.Offset != end {
		c.mu.Unlock()
		return
	}
	final := strings.TrimSuffix(path, ".part")
	dl.Status = "done"
	dl.Path = final
	dl.Speed = 0
	c.mu.Unlock()
	if path != final {
		os.Rename(path, final)
	}
	log.Printf("download complete: %s from %s", name, shortID(from))
	c.notify("Téléchargement terminé", name)
	c.promoteDownloads()
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// pushIndexes uploads one encrypted index per joined community.
// Presence is sent first: the server refuses an index from a peer it has not seen.
// A list already accepted during this run is not sent again. Startup uses
// pushIndexesAtStart so a restart still delivers the index the server may have dropped.
// A refused upload is not recorded, so the next call tries again.
func (c *Client) pushIndexes() {
	c.pushIndexesOnce(false)
}

// pushIndexesAtStart uploads each joined community once per process start.
// The server may have dropped its in-memory copy, so a known fingerprint is
// sent again. The upload is skipped only when presence says a copy is still
// held and the current names match the last upload that server accepted.
// A newer local index is sent even when that held copy is an older list.
func (c *Client) pushIndexesAtStart() {
	held := c.sendPresence(false)
	c.pushIndexesFrom(true, "", held)
}

// pushIndexesOnce uploads each community index.
// startup forces that send. Otherwise a fingerprint already accepted is skipped,
// so adding a folder that does not change the published names does not upload again.
// Presence is sent without honoring a refresh header: this function is already
// the upload, and reading the header here would start a second one.
func (c *Client) pushIndexesOnce(startup bool) {
	c.sendAllPresence()
	c.pushIndexesFrom(startup, "", nil)
}

// pushIndexesFrom uploads joined communities.
// only limits the send to one community when it is not empty.
// force sends even when the published names match the last accepted upload.
// held lists communities for which the server still has a copy. That copy
// may be older than the local index. The upload is skipped only when the
// current fingerprint matches the last accepted upload, including on a
// forced startup send. A different fingerprint is uploaded.
// The caller has already announced presence, or does so itself.
func (c *Client) pushIndexesFrom(force bool, only string, held map[string]bool) {
	c.mu.RLock()
	server := c.config.ServerURL
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	var metas []files.FileMeta
	for _, m := range c.fileIdx {
		metas = append(metas, m)
	}
	c.mu.RUnlock()
	pushed := c.readIndexPush()
	for _, comm := range comms {
		if comm.ID == "" || (only != "" && comm.ID != only) {
			continue
		}
		list := metasForCommunity(metas, comm)
		sum := indexFingerprint(list)
		if held[comm.ID] && !indexPushDue(pushed[comm.ID], sum) {
			log.Printf("index still on server for %s, not pushed", shortID(comm.ID))
			continue
		}
		if !force && !indexPushDue(pushed[comm.ID], sum) {
			log.Printf("index unchanged for %s, not pushed", shortID(comm.ID))
			continue
		}
		blob, err := index.EncryptFileIndex(comm.Secret, list)
		if err != nil {
			continue
		}
		go c.postIndex(server, comm.ID, sum, blob)
	}
}

// postIndex sends one encrypted index and records the fingerprint only on success.
// The status line is logged without the blob, so a refusal does not reveal file names.
func (c *Client) postIndex(server, cid, sum string, blob []byte) {
	ts := time.Now().Unix()
	b64 := base64.StdEncoding.EncodeToString(blob)
	sig := c.identity.Sign(cid, c.identity.ID, ts, []byte(b64))
	body := map[string]any{
		"community_id": cid,
		"peer_id":      c.identity.ID,
		"blob":         b64,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(c.identity.PublicKey),
	}
	jb, err := json.Marshal(body)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/v1/index", bytes.NewReader(jb))
	if err != nil {
		log.Printf("index push: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("index push: %v", err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		log.Printf("index push refused: %s", resp.Status)
		return
	}
	c.markIndexPushed(cid, sum)
}

// heartbeatInterval is how often the client refreshes the server link and the peer list.
const heartbeatInterval = 4 * time.Second

// wallSyncInterval keeps the encrypted wall download slower than the heartbeat,
// so a short heartbeat does not reload the wall on every tick.
const wallSyncInterval = 30 * time.Second

// wallPageSize is how many wall messages one load adds.
// The button that asks for older messages stays hidden until a full page is not enough.
const wallPageSize = 5

// heartbeatLoop keeps presence, the peer list, and the server banner fresh.
// The wall is refreshed on its own, slower cadence.
func (c *Client) heartbeatLoop() {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	var lastWall time.Time
	beat := func() {
		c.probeServer()
		c.sendPresence(true)
		c.refreshModerator()
		c.refreshModPolicies()
		c.refreshWallPosts()
		c.refreshWordFilters()
		c.refreshPeers()
		c.retryChatDeliveries()
		c.mu.RLock()
		up := c.serverOK
		c.mu.RUnlock()
		if up && (lastWall.IsZero() || time.Since(lastWall) >= wallSyncInterval) {
			lastWall = time.Now()
			// Presence carries the wall revision once the server is new enough.
			// Until that header has been seen, keep the timed download.
			if !c.wallHintsSeen() {
				go c.syncAllWalls()
			}
			go c.pullWorkflowHooks()
		}
	}
	beat()
	for range ticker.C {
		beat()
	}
}

// syncAllWalls downloads the encrypted wall of every joined community.
func (c *Client) syncAllWalls() {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	c.mu.RUnlock()
	for _, comm := range comms {
		c.syncWall(comm.ID, comm.Secret, 0)
	}
}

// sendAllPresence tells the server this client is still here.
// A failed call is not logged: probeServer records connected or disconnected.
// A refresh header on this path is ignored. The heartbeat uses sendPresence
// so an upload does not start a second upload from its own presence.
func (c *Client) sendAllPresence() {
	c.sendPresence(false)
}

// sendPresence tells the server this client is still here.
// honorRefresh uploads the index when the server asks, and applies the wall
// and signal hints. A renewal ("1") waits indexRefreshGap. A missing index
// ("2") waits indexMissingRefreshGap. The returned set lists communities
// whose index the server still holds. A failed call is not logged.
func (c *Client) sendPresence(honorRefresh bool) map[string]bool {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	endpoint := advertisedListenAddr(c.config.ListenAddr)
	server := c.config.ServerURL
	name := c.config.Nickname
	c.mu.RUnlock()
	held := map[string]bool{}
	for _, comm := range comms {
		reply, err := client.SendPresence(server, comm.ID, endpoint, name, c.identity)
		if err != nil {
			continue
		}
		c.noteServerVersion(reply.Version)
		if reply.IndexHeld {
			held[comm.ID] = true
		}
		if honorRefresh && reply.Refresh != "" {
			c.noteIndexRefresh(comm.ID, reply.Refresh)
		}
		if honorRefresh {
			c.noteWallRev(comm, reply)
			c.noteSignal(comm, reply)
		}
		c.noteThemeRev(reply.ThemesRev)
	}
	return held
}

// noteServerVersion logs the server build once, and again only if it changes.
// An empty value means the server did not accept this client, so nothing is written.
func (c *Client) noteServerVersion(v string) {
	v = strings.TrimSpace(v)
	if v == "" || strings.ContainsAny(v, "\r\n") {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.serverVer == v {
		return
	}
	c.serverVer = v
	log.Printf("server version %s", v)
}

// peerEventLoop waits on the server for joins, leaves, and nickname or endpoint changes.
// A missed stretch of events reloads the full list. A down server pauses two seconds.
func (c *Client) peerEventLoop() {
	hc := &http.Client{Timeout: 30 * time.Second}
	var mu sync.Mutex
	since := map[string]int64{}
	for {
		c.mu.RLock()
		comms := append([]CommunityConfig(nil), c.config.Communities...)
		server := c.config.ServerURL
		c.mu.RUnlock()
		if len(comms) == 0 {
			time.Sleep(2 * time.Second)
			continue
		}
		failed := 0
		var wg sync.WaitGroup
		for _, comm := range comms {
			mu.Lock()
			cursor := since[comm.ID]
			mu.Unlock()
			wg.Add(1)
			go func(id string, cursor int64) {
				defer wg.Done()
				page, err := client.WaitPeerEvents(server, id, cursor, c.identity, hc)
				if err != nil {
					mu.Lock()
					failed++
					mu.Unlock()
					return
				}
				mu.Lock()
				if page.Seq >= since[id] {
					since[id] = page.Seq
				}
				mu.Unlock()
				if page.Reset {
					c.refreshPeers()
					return
				}
				c.applyPeerEvents(id, page)
			}(comm.ID, cursor)
		}
		wg.Wait()
		mu.Lock()
		allFailed := failed == len(comms)
		mu.Unlock()
		if allFailed {
			time.Sleep(2 * time.Second)
		}
	}
}

// applyPeerEvents updates one community's member list from a server push.
func (c *Client) applyPeerEvents(cid string, page client.PeerEventPage) {
	if len(page.Events) == 0 {
		return
	}
	c.mu.Lock()
	list := append([]PeerView(nil), c.peers[cid]...)
	save := false
	for _, ev := range page.Events {
		if ev.PeerID == "" || ev.PeerID == c.identity.ID {
			continue
		}
		if !ev.Online {
			kept := make([]PeerView, 0, len(list))
			for _, p := range list {
				if p.PeerID != ev.PeerID {
					kept = append(kept, p)
				}
			}
			list = kept
			continue
		}
		delete(c.relayMode, ev.PeerID)
		found := false
		for i := range list {
			if list[i].PeerID != ev.PeerID {
				continue
			}
			list[i].Endpoint = ev.Endpoint
			list[i].Name = ev.Name
			list[i].LastSeen = time.Now().Unix()
			found = true
			break
		}
		if !found {
			list = append(list, PeerView{
				PeerID:   ev.PeerID,
				Endpoint: ev.Endpoint,
				Name:     ev.Name,
				LastSeen: time.Now().Unix(),
			})
		}
		if ev.Endpoint != "" && c.config.RecentPeers[ev.PeerID] != ev.Endpoint {
			if c.config.RecentPeers == nil {
				c.config.RecentPeers = map[string]string{}
			}
			c.config.RecentPeers[ev.PeerID] = ev.Endpoint
			save = true
		}
	}
	c.peers[cid] = list
	c.mu.Unlock()
	if save {
		if err := c.saveConfig(); err != nil {
			log.Printf("save config: %v", err)
		}
	}
	c.autoConnectCommunity(cid)
}

func (c *Client) refreshPeers() {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	c.mu.RUnlock()

	for _, comm := range comms {
		list, err := client.FetchPeers(server, comm.ID, c.identity)
		if err != nil {
			continue
		}
		var views []PeerView
		for _, p := range list {
			views = append(views, PeerView{
				PeerID:   p.PeerID,
				Endpoint: p.Endpoint,
				Name:     p.Name,
				LastSeen: p.LastSeen,
			})
		}
		c.mu.Lock()
		c.peers[comm.ID] = views
		changed := false
		profileChanged := false
		for _, p := range views {
			if c.config.RecentPeers[p.PeerID] != p.Endpoint {
				c.config.RecentPeers[p.PeerID] = p.Endpoint
				changed = true
			}
			if c.notePresenceProfile(p.PeerID, comm.ID, p.Name) {
				profileChanged = true
			}
		}
		c.mu.Unlock()
		if changed {
			c.saveConfig()
		}
		if profileChanged {
			c.saveProfiles()
		}
		c.autoConnectCommunity(comm.ID)
	}
	c.resumePending()
	c.reassignStalled()
}

// autoConnectCommunity starts one outgoing connection for each newly online peer.
func (c *Client) autoConnectCommunity(cid string) {
	c.mu.RLock()
	if c.identity == nil || c.config.ServerURL == "" {
		c.mu.RUnlock()
		return
	}
	var secret string
	for _, comm := range c.config.Communities {
		if comm.ID == cid {
			secret = comm.Secret
			break
		}
	}
	peers := append([]PeerView(nil), c.peers[cid]...)
	server := c.config.ServerURL
	c.mu.RUnlock()
	if secret == "" {
		return
	}
	for _, peer := range peers {
		// A stable ID ordering makes exactly one endpoint initiate each connection.
		if peer.PeerID == "" || c.identity.ID > peer.PeerID || peer.Endpoint == "" {
			continue
		}
		key := cid + "|" + peer.PeerID
		c.mu.Lock()
		_, connected := c.conns[peer.PeerID]
		if connected || c.relayMode[peer.PeerID] || c.dialing[key] {
			c.mu.Unlock()
			continue
		}
		c.dialing[key] = true
		c.mu.Unlock()
		go c.connectPeer(cid, peer.PeerID, peer.Endpoint, secret, server, key)
	}
}

// connectPeer establishes a direct link, then requests reciprocal dialing for relay fallback.
func (c *Client) connectPeer(cid, peerID, endpoint, secret, server, key string) {
	defer func() {
		c.mu.Lock()
		delete(c.dialing, key)
		c.mu.Unlock()
	}()
	sec, err := client.DialPeer(endpoint, secret, c.identity, cid)
	if err != nil {
		c.mu.Lock()
		c.relayMode[peerID] = true
		if c.linkCommunity == nil {
			c.linkCommunity = map[string]string{}
		}
		c.linkCommunity[peerID] = cid
		c.mu.Unlock()
		go c.shareProfileWith(peerID, cid, nil, server)
		if signalErr := client.SendSignal(server, cid, peerID, "DIAL "+advertisedListenAddr(c.config.ListenAddr), c.identity); signalErr != nil {
			log.Printf("automatic connection to %s failed; relay signal: %v", peerID[:8], signalErr)
		}
		return
	}
	c.mu.Lock()
	if existing := c.conns[peerID]; existing != nil {
		c.mu.Unlock()
		sec.Close()
		return
	}
	c.conns[peerID] = sec
	delete(c.relayMode, peerID)
	if c.linkCommunity == nil {
		c.linkCommunity = map[string]string{}
	}
	c.linkCommunity[peerID] = cid
	c.mu.Unlock()
	log.Printf("automatic P2P connection established with %s in community %s", peerID[:8], cid[:8])
	go c.shareProfileWith(peerID, cid, sec, server)
	go c.sendPendingChatToPeer(peerID)
	go c.resumePending()
	go c.messageLoop(sec, peerID, cid)
}

// reassignStalled moves a stalled active download to a faster connected peer.
// The send happens after the lock is released: writeLimited needs that same lock.
// An interrupted row becomes queued when no slot is free, so it does not jump the limit.
func (c *Client) reassignStalled() {
	now := time.Now().Unix()
	c.mu.Lock()
	var connected []string
	for id, sec := range c.conns {
		if sec != nil && !c.relayMode[id] {
			connected = append(connected, id)
		}
	}
	if len(connected) == 0 {
		c.mu.Unlock()
		return
	}
	var jobs []downloadJob
	limit := transferSlots(c.config.MaxDownloads, defaultMaxDownloads)
	for key, dl := range c.downloads {
		if dl == nil || (dl.Status != "active" && dl.Status != "interrupted") {
			continue
		}
		_, stillConnected := c.conns[dl.PeerID]
		stalled := !stillConnected || c.relayMode[dl.PeerID] || (dl.LastData > 0 && now-dl.LastData > 45)
		if !stalled {
			continue
		}
		var newPeer string
		var best int64 = -1
		for _, id := range connected {
			if id == dl.PeerID {
				continue
			}
			sc := c.peerScores[id]
			if sc > best {
				best = sc
				newPeer = id
			}
		}
		if newPeer == "" && len(connected) > 0 {
			newPeer = connected[0]
		}
		if newPeer == "" {
			continue
		}
		remainingStart := dl.Offset
		remainingLen := dl.Total - remainingStart
		if dl.End > dl.Offset {
			span := dl.End - dl.Offset
			if span < remainingLen {
				remainingLen = span
			}
		}
		if remainingLen <= 0 {
			continue
		}
		if dl.Status != "active" && countTransfer(c.downloads, "active") >= limit {
			dl.Status = "queued"
			dl.QueuedAt = time.Now().UnixNano()
			continue
		}
		old := dl.PeerID
		delete(c.downloads, key)
		dl.PeerID = newPeer
		dl.Status = "active"
		dl.LastData = now
		dl.Offset = remainingStart
		dl.End = remainingStart + remainingLen
		c.downloads[newPeer+"|"+dl.Name] = dl
		jobs = append(jobs, downloadJob{
			peer: newPeer, name: dl.Name, offset: remainingStart, length: remainingLen, conn: c.conns[newPeer],
		})
		log.Printf("reassigned %s [%d..] from %s → %s", dl.Name, remainingStart, shortID(old), shortID(newPeer))
	}
	c.mu.Unlock()
	for _, job := range jobs {
		c.sendDownloadGET(job)
	}
}

// resumePending starts queued downloads and uploads whose peers are connected again.
// A paused download stays paused. An interrupted one returns to the tail of the queue.
func (c *Client) resumePending() {
	c.mu.Lock()
	now := time.Now().UnixNano()
	for _, dl := range c.downloads {
		if dl != nil && dl.Status == "interrupted" {
			dl.Status = "queued"
			dl.QueuedAt = now
			dl.Speed = 0
		}
	}
	c.mu.Unlock()
	c.promoteDownloads()
	c.promoteUploads()
}

// ensureUIToken creates the local UI secret on first run and stores it.
// saveConfig must not be called while c.mu is held: it locks the same mutex.
func (c *Client) ensureUIToken() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.config.UIToken != "" {
		return
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		log.Printf("ui token: %v", err)
		return
	}
	c.config.UIToken = fmt.Sprintf("%x", b)
	if err := c.writeConfig(); err != nil {
		log.Printf("save config: %v", err)
	}
}

// inviteFilename keeps a community name safe inside a download header.
func inviteFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "invitation"
	}
	return b.String()
}

// checkUIAuth allows the request when it presents the local UI token
// via header, query string, or the cookie set by the first visit.
func (c *Client) checkUIAuth(w http.ResponseWriter, r *http.Request) bool {
	c.mu.RLock()
	token := c.config.UIToken
	c.mu.RUnlock()
	if token == "" {
		return true
	}
	got := r.Header.Get("X-F2F-Token")
	if got == "" {
		got = r.URL.Query().Get("token")
	}
	if got == "" {
		if ck, err := r.Cookie("f2f_token"); err == nil {
			got = ck.Value
		}
	}
	if got != token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	// Opening the logged URL once authorizes later same-origin fetches and links.
	if r.URL.Query().Get("token") == token {
		http.SetCookie(w, &http.Cookie{
			Name:     "f2f_token",
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
	}
	return true
}

func (c *Client) handleUI(w http.ResponseWriter, r *http.Request) {
	if !c.checkUIAuth(w, r) {
		return
	}
	switch r.URL.Path {
	case "/":
		c.renderHome(w)
	case "/f2f_alt.png", "/docs/f2f_alt.png":
		c.handleIcon(w, r)
	case "/state":
		c.handleState(w, r)
	case "/browse":
		c.handleBrowse(w, r)
	case "/remove-dir":
		c.handleRemoveDir(w, r)
	case "/set-server":
		c.handleSetServer(w, r)
	case "/set-language":
		c.handleSetLanguage(w, r)
	case "/set-template":
		c.handleSetTemplate(w, r)
	case "/templates":
		c.handleTemplateList(w, r)
	case "/template-preview":
		c.handleTemplatePreview(w, r)
	case "/template-report":
		c.handleTemplateReport(w, r)
	case "/template-ignore":
		c.handleTemplateIgnore(w, r)
	case "/template-remove":
		c.handleTemplateRemove(w, r)
	case "/settings":
		c.handleSettings(w, r)
	case "/nickname":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var nickReq struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&nickReq); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		name, ok := protocol.CleanNickname(nickReq.Name)
		if !ok {
			http.Error(w, "pseudonyme refusé", http.StatusBadRequest)
			return
		}
		c.mu.Lock()
		c.config.Nickname = name
		c.mu.Unlock()
		if err := c.saveConfig(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		go c.sendAllPresence()
		go c.announceProfile()
		w.WriteHeader(http.StatusNoContent)
	case "/index-pause":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var pauseReq struct {
			Pause bool `json:"pause"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 256)).Decode(&pauseReq); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		c.setIndexPaused(pauseReq.Pause)
		w.WriteHeader(http.StatusNoContent)
	case "/server-info":
		c.handleServerInfo(w, r)
	case "/prepare-image":
		c.handlePrepareImage(w, r)
	case "/avatar":
		c.handleAvatar(w, r)
	case "/mute":
		c.handleMute(w, r)
	case "/wall-delete":
		c.handleWallDelete(w, r)
	case "/wall-ignore":
		c.handleWallIgnore(w, r)
	case "/wall-react":
		c.handleWallReact(w, r)
	case "/wall-older":
		c.handleWallOlder(w, r)
	case "/config":
		c.mu.RLock()
		defer c.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(c.config)
	case "/git-update":
		c.handleGitUpdate(w, r)
	case "/git-auto":
		c.handleGitAuto(w, r)
	case "/backup-offer":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Community string `json:"community"`
			QuotaGB   int    `json:"quota_gb"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		c.offerBackup(req.Community, req.QuotaGB)
		w.WriteHeader(http.StatusNoContent)
	case "/backup-request":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Path      string `json:"path"`
			Community string `json:"community"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if err := c.requestBackup(req.Path, req.Community); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Write([]byte("sauvegarde demandée (expérimental)"))
	case "/upload-template":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseMultipartForm(2 << 20); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("archive")
		if err != nil {
			http.Error(w, "missing archive", http.StatusBadRequest)
			return
		}
		defer file.Close()
		name := templates.CapitalizeName(r.FormValue("name"))
		if name == "" {
			name = "Custom"
		}
		// forward to server (server will extract + sanitize)
		data, _ := io.ReadAll(file)
		html, css, err := templates.ExtractTemplate(data)
		if err != nil {
			http.Error(w, "archive rejected: "+err.Error(), http.StatusBadRequest)
			return
		}
		// The signature names this client as the user who uploaded the theme.
		// author stays unset: that field is a free label, not this user.
		payload := map[string]any{
			"name": name,
			"html": html,
			"css":  css,
		}
		if c.identity != nil {
			peer, pub, sig, ts := c.signTemplate(protocol.TemplateUploadPayload(templates.ID(name, html)))
			payload["peer_id"] = peer
			payload["public_key"] = pub
			payload["signature"] = sig
			payload["timestamp"] = ts
		}
		jb, _ := json.Marshal(payload)
		resp, err := http.Post(c.config.ServerURL+"/v1/templates", "application/json", bytes.NewReader(jb))
		if err != nil {
			http.Error(w, "server unreachable", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		// An accepted upload is kept here so this theme can be chosen again
		// if the server later stops answering.
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if err := storeCachedTemplate(templates.ID(name, html), name, css, ""); err != nil {
				log.Printf("template cache: %v", err)
			}
		}
		io.Copy(w, resp.Body)
	case "/chat":
		c.mu.RLock()
		defer c.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(c.chat)
	case "/wall":
		if r.Method == http.MethodPost {
			var req struct {
				Community string `json:"community"`
				Text      string `json:"text"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || strings.TrimSpace(req.Text) == "" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			var cid string
			c.mu.RLock()
			for _, comm := range c.config.Communities {
				if comm.Name == req.Community || comm.ID == req.Community {
					cid = comm.ID
					break
				}
			}
			c.mu.RUnlock()
			if cid == "" {
				http.Error(w, "unknown community", http.StatusBadRequest)
				return
			}
			warn, err := c.postReviewedWall(cid, req.Text)
			if err != nil {
				if errors.Is(err, errWallBlocked) {
					writePlain(w, http.StatusBadRequest, errWallBlocked.Error())
					return
				} else if errors.Is(err, errWallBanned) {
					writePlain(w, http.StatusBadRequest, errWallBanned.Error())
					return
				}
				if errors.Is(err, errWallReviewDown) {
					writePlain(w, http.StatusServiceUnavailable, errWallReviewDown.Error())
					return
				}
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if warn {
				writePlain(w, http.StatusOK, "warn")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// GET
		c.mu.RLock()
		defer c.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(c.wall)
	case "/wall-report":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Community string `json:"community"`
			TS        int64  `json:"ts"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if err := c.reportWallMessage(req.Community, req.TS); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "/send":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Community string `json:"community"`
			Text      string `json:"text"`
			To        string `json:"to"` // empty = broadcast chat
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || strings.TrimSpace(req.Text) == "" {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		var cid string
		c.mu.RLock()
		for _, comm := range c.config.Communities {
			if comm.Name == req.Community || comm.ID == req.Community {
				cid = comm.ID
				break
			}
		}
		c.mu.RUnlock()
		if req.To != "" {
			if err := c.sendPM(cid, req.To, req.Text); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		} else {
			if cid == "" {
				http.Error(w, "unknown community", http.StatusBadRequest)
				return
			}
			if err := c.broadcastChat(cid, req.Text); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	case "/downloads":
		c.mu.RLock()
		defer c.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		var list []*Download
		for _, d := range c.downloads {
			list = append(list, d)
		}
		json.NewEncoder(w).Encode(list)
	case "/search-results":
		c.mu.RLock()
		defer c.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(c.searchResults["latest"])
	case "/manual":
		c.handleManual(w, r)
	case "/search":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Query string `json:"query"`
			Kind  string `json:"kind"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
		q, qok := acceptSearchQuery(req.Query)
		kind, kok := acceptSearchKind(req.Kind)
		c.mu.Lock()
		if !c.lastUISearch.IsZero() && time.Since(c.lastUISearch) < searchInterval {
			c.searchStatus = "slow"
			c.mu.Unlock()
			log.Printf("search ignored: too fast")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c.lastUISearch = time.Now()
		c.searchResults["latest"] = nil
		if !qok || !kok {
			c.searchStatus = "need_query"
			c.searchQuery = ""
			c.searchKind = ""
			c.mu.Unlock()
			log.Printf("search rejected: query must be %d to %d characters and the type must be known", searchQueryMin, searchQueryMax)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c.searchQuery = q
		c.searchKind = kind
		c.searchUntil = time.Now().Add(20 * time.Second)
		indexed := len(c.fileIdx)
		var fast, slow []string
		for id := range c.conns {
			if c.peerScores[id] > 100_000 { // >100 KB/s
				fast = append(fast, id)
			} else {
				slow = append(slow, id)
			}
		}
		c.mu.Unlock()

		local := c.searchLocal(q, kind)
		if len(local) > maxSearchHits {
			local = local[:maxSearchHits]
		}
		c.mu.Lock()
		for _, m := range local {
			c.searchResults["latest"] = append(c.searchResults["latest"], SearchHit{
				Name: m.Name, Size: m.Size, Hash: m.Hash, PeerID: c.identity.ID,
				Local: true, Path: m.Path,
			})
		}
		peers := len(fast) + len(slow)
		switch {
		case len(local) > 0:
			c.searchStatus = "ok"
		case indexed == 0 && peers == 0:
			c.searchStatus = "no_index"
		case peers == 0:
			c.searchStatus = "no_peers"
		default:
			c.searchStatus = "asked"
		}
		c.mu.Unlock()
		log.Printf("search %q: %d local hit(s), %d peer(s), %d indexed file(s)", q, len(local), peers, indexed)

		c.replaceSeenHits(q, kind)
		go c.refreshNetworkIndexes(q, kind)
		if peers == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		b, err := files.Encode("SEARCH", files.SearchReq{Query: q, Kind: kind})
		if err != nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c.mu.RLock()
		for _, id := range fast {
			if sec, live := c.conns[id]; live {
				sec.WriteMessage(b)
			}
		}
		c.mu.RUnlock()
		go func() {
			time.Sleep(800 * time.Millisecond)
			c.mu.RLock()
			n := peerResultCount(c.searchResults["latest"])
			still := c.searchQuery == q
			c.mu.RUnlock()
			if !still || n >= minPeerHitsBeforeSlow {
				return
			}
			c.mu.RLock()
			for _, id := range slow {
				if sec, live := c.conns[id]; live {
					sec.WriteMessage(b)
				}
			}
			c.mu.RUnlock()
		}()
		w.WriteHeader(http.StatusNoContent)
	case "/open-location":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Path string `json:"path"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if err := c.revealLocation(req.Path); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "/open-download-folder":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if err := c.revealDownloadedFolder(req.Name); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "/download":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Peer  string   `json:"peer"`
			Peers []string `json:"peers"` // optional multi-source
			Name  string   `json:"name"`
			Size  int64    `json:"size"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if !acceptTransferName(req.Name) || req.Size < 0 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(req.Peers) > 1 {
			// Use only distinct, connected direct sources and cap fan-out so a
			// crafted local request cannot create unbounded transfer workers.
			c.mu.RLock()
			seen := make(map[string]bool, len(req.Peers))
			peers := make([]string, 0, min(len(req.Peers), maxDownloadSources))
			for _, id := range req.Peers {
				if !validHexID(id) || seen[id] || c.relayMode[id] {
					continue
				}
				if _, connected := c.conns[id]; !connected {
					continue
				}
				seen[id] = true
				peers = append(peers, id)
				if len(peers) == maxDownloadSources {
					break
				}
			}
			c.mu.RUnlock()
			if len(peers) == 0 {
				http.Error(w, "no connected direct sources", http.StatusServiceUnavailable)
				return
			}
			var accepted bool
			if len(peers) > 1 {
				accepted = c.startMultiDownload(req.Name, req.Size, peers)
			} else {
				accepted = c.startDownload(peers[0], req.Name, req.Size)
			}
			if !accepted {
				http.Error(w, "trop de téléchargements", http.StatusTooManyRequests)
				return
			}
		} else {
			peer := req.Peer
			if peer == "" && len(req.Peers) == 1 {
				peer = req.Peers[0]
			}
			if !validHexID(peer) {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			c.mu.RLock()
			if c.relayMode[peer] {
				c.mu.RUnlock()
				http.Error(w, "file sharing disabled in relay mode", http.StatusForbidden)
				return
			}
			c.mu.RUnlock()
			if !c.startDownload(peer, req.Name, req.Size) {
				http.Error(w, "trop de téléchargements", http.StatusTooManyRequests)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	case "/download-control":
		c.handleDownloadControl(w, r)
	case "/hook":
		c.handleHook(w, r)
	case "/mod-policy":
		c.handleModPolicy(w, r)
	case "/wall-post":
		c.handleWallPost(w, r)
	case "/word-filter":
		c.handleWordFilter(w, r)
	case "/terms-accept":
		c.handleTermsAccept(w, r)
	case "/leave":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var leaveReq struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&leaveReq); err != nil || leaveReq.ID == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if err := c.leaveCommunity(leaveReq.ID); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "/transfer":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var transferReq struct {
			Community string `json:"community"`
			Target    string `json:"target"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&transferReq); err != nil || transferReq.Community == "" || transferReq.Target == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if err := c.transferCommunity(transferReq.Community, transferReq.Target); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "/add-community":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Name   string `json:"name"`
			Secret string `json:"secret"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" || req.Secret == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if err := c.addCommunity(req.Name, req.Secret); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "/download-dir":
		c.handleDownloadDir(w, r)
	case "/add-dir":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Dir       string `json:"dir"`
			Community string `json:"community"` // optional
			Confirm   bool   `json:"confirm"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil || req.Dir == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if err := c.addSharedDir(req.Dir, req.Community, req.Confirm); err != nil {
			// Short tokens: the page translates them. A newline would break the comparison.
			if errors.Is(err, errShareConfirm) {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusConflict)
				_, _ = io.WriteString(w, "confirm")
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "refused")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "/bot":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Community string `json:"community"`
			Message   string `json:"message"`
			Profile   string `json:"profile"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Message == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if clearCommand(req.Message) {
			c.clearBotChat()
			c.mu.RLock()
			server := c.config.ServerURL
			lang := c.config.Language
			var cid string
			for _, comm := range c.config.Communities {
				if comm.Name == req.Community || comm.ID == req.Community || req.Community == "" {
					cid = comm.ID
					break
				}
			}
			if cid == "" && len(c.config.Communities) > 0 {
				cid = c.config.Communities[0].ID
			}
			c.mu.RUnlock()
			if cid != "" && server != "" {
				// The window is already empty. The model context is empty only after the server confirms.
				if err := client.DropBotMemory(server, cid, lang, c.identity); err != nil {
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					w.WriteHeader(http.StatusBadGateway)
					_, _ = io.WriteString(w, "context")
					return
				}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]string{"reply": ""})
			return
		}
		var cid, commName, lang string
		c.mu.RLock()
		lang = c.config.Language
		for _, comm := range c.config.Communities {
			if comm.Name == req.Community || comm.ID == req.Community || req.Community == "" {
				cid = comm.ID
				commName = comm.Name
				break
			}
		}
		if cid == "" && len(c.config.Communities) > 0 {
			cid = c.config.Communities[0].ID
			commName = c.config.Communities[0].Name
		}
		server := c.config.ServerURL
		c.mu.RUnlock()
		adminReply, adminCommand := c.runPeerActionCommand(cid, req.Message)
		streaming := strings.Contains(r.Header.Get("Accept"), "application/x-ndjson") && !adminCommand && !botCommand(req.Message)
		var streamEncoder *json.Encoder
		var streamFlusher http.Flusher
		if streaming {
			streamEncoder = json.NewEncoder(w)
			streamFlusher, _ = w.(http.Flusher)
			w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache, no-transform")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
		}
		writeStreamEvent := func(event map[string]any) error {
			if err := streamEncoder.Encode(event); err != nil {
				return err
			}
			if streamFlusher != nil {
				streamFlusher.Flush()
			}
			return nil
		}
		if !botCommand(req.Message) {
			req.Message = c.maskChat(cid, req.Message)
		}
		var reply string
		var commandRTT time.Duration
		if adminCommand {
			reply = adminReply
		} else if cid == "" {
			reply = c.localBot(lang, req.Message)
		} else if name, claim := claimTarget(req.Message); claim && name != "" && !strings.EqualFold(name, commName) && !strings.EqualFold(name, cid) {
			// The request is already bound to the open community. A different name must not claim it by surprise.
			reply = i18n.Dict(lang)["claim_wrong_community"]
		} else {
			started := time.Now()
			var got string
			var err error
			if streaming {
				var raw strings.Builder
				nextPreview := 16
				got, err = client.AskBotProfileStreamContext(r.Context(), server, cid, req.Message, lang, req.Profile, c.identity, func(chunk string) error {
					raw.WriteString(chunk)
					if raw.Len() < nextPreview || raw.Len() > maxBotStreamPreview {
						return nil
					}
					nextPreview = raw.Len() + 16
					return writeStreamEvent(map[string]any{"text": c.maskChat(cid, raw.String())})
				})
			} else {
				got, err = client.AskBotProfile(server, cid, req.Message, lang, req.Profile, c.identity)
			}
			commandRTT = time.Since(started)
			if err != nil {
				if req.Profile == "expert" {
					if streaming {
						_ = writeStreamEvent(map[string]any{"error": err.Error()})
						return
					}
					http.Error(w, err.Error(), http.StatusBadGateway)
					return
				}
				reply = c.localBot(lang, req.Message)
				commandRTT = 0
			} else {
				reply = got
			}
		}
		if isDiagQuery(req.Message) {
			reply = strings.TrimRight(reply, "\n") + "\n" + c.localDiag(commandRTT)
		}
		reply = c.maskChat(cid, reply)
		c.appendPM("bot", c.identity.ID, req.Message)
		c.appendPM("bot", "bot", reply)
		if streaming {
			_ = writeStreamEvent(map[string]any{"text": reply, "done": true})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"reply": reply})
	case "/mod":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Community string `json:"community"`
			Target    string `json:"target"`
			Action    string `json:"action"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		err := client.Moderate(c.config.ServerURL, req.Community, req.Action, req.Target, c.identity)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "/invite-file":
		if r.Method != http.MethodGet {
			http.Error(w, "GET only", http.StatusMethodNotAllowed)
			return
		}
		id := r.URL.Query().Get("id")
		if id == "" {
			http.Error(w, "missing", http.StatusBadRequest)
			return
		}
		c.mu.RLock()
		var name, secret, server string
		for _, comm := range c.config.Communities {
			if comm.ID == id {
				name, secret = comm.Name, comm.Secret
				break
			}
		}
		server = c.config.ServerURL
		c.mu.RUnlock()
		if name == "" || secret == "" {
			http.Error(w, "communauté inconnue", http.StatusNotFound)
			return
		}
		inv := invite.New(name, secret, server)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="`+inviteFilename(name)+`.f2finvite"`)
		json.NewEncoder(w).Encode(inv)
	case "/import-invite":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var inv invite.File
		if err := json.NewDecoder(r.Body).Decode(&inv); err != nil {
			http.Error(w, "bad invite", http.StatusBadRequest)
			return
		}
		if err := inv.Validate(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := c.addCommunity(inv.Name, inv.Secret); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if inv.Server != "" {
			c.mu.Lock()
			c.config.ServerURL = inv.Server
			c.mu.Unlock()
			c.saveConfig()
		}
		w.WriteHeader(http.StatusNoContent)
	case "/connect":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Community string `json:"community"`
			Peer      string `json:"peer"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		// find endpoint
		c.mu.RLock()
		var endpoint, secret, cid string
		for id, peers := range c.peers {
			if id == req.Community || (len(id) >= 8 && id[:8] == req.Community) {
				cid = id
				for _, p := range peers {
					if p.PeerID == req.Peer || (len(p.PeerID) >= 8 && p.PeerID[:8] == req.Peer) {
						endpoint = p.Endpoint
						break
					}
				}
			}
		}
		for _, comm := range c.config.Communities {
			if comm.ID == cid {
				secret = comm.Secret
				break
			}
		}
		c.mu.RUnlock()
		if endpoint == "" || secret == "" {
			http.Error(w, "peer or community not found", http.StatusNotFound)
			return
		}
		// try direct
		sec, err := client.DialPeer(endpoint, secret, c.identity, cid)
		if err != nil {
			// fallback: mark as relay mode and signal
			c.mu.Lock()
			c.relayMode[req.Peer] = true
			if c.linkCommunity == nil {
				c.linkCommunity = map[string]string{}
			}
			c.linkCommunity[req.Peer] = cid
			server := c.config.ServerURL
			c.mu.Unlock()
			go c.shareProfileWith(req.Peer, cid, nil, server)
			if signalErr := client.SendSignal(server, cid, req.Peer, "DIAL "+advertisedListenAddr(c.config.ListenAddr), c.identity); signalErr != nil {
				http.Error(w, fmt.Sprintf("direct failed (%v); relay signaling failed (%v)", err, signalErr), http.StatusBadGateway)
				return
			}
			fmt.Fprintf(w, "direct failed (%v), switched to relay mode", err)
			return
		}
		c.mu.Lock()
		c.conns[req.Peer] = sec
		delete(c.relayMode, req.Peer)
		if c.linkCommunity == nil {
			c.linkCommunity = map[string]string{}
		}
		c.linkCommunity[req.Peer] = cid
		server := c.config.ServerURL
		c.mu.Unlock()
		go c.shareProfileWith(req.Peer, cid, sec, server)
		go c.sendPendingChatToPeer(req.Peer)
		go c.resumePending()
		go c.messageLoop(sec, req.Peer, cid)
		fmt.Fprint(w, "connected")
	default:
		http.NotFound(w, r)
	}
}

// localBot answers when the server cannot.
// lang selects the same /help text as the server. The other replies stay in French.
func (c *Client) localBot(lang, msg string) string {
	lower := strings.ToLower(strings.TrimSpace(msg))
	switch {
	case lower == "/wall" || strings.Contains(lower, "mur") || strings.Contains(lower, "résumé"):
		c.mu.RLock()
		var total int
		for _, msgs := range c.wall {
			total += len(msgs)
		}
		c.mu.RUnlock()
		return fmt.Sprintf("Le mur permanent contient actuellement %d message(s) au total (toutes communautés). Consulte la section Wall ou GET /wall.", total)
	case lower == "/help":
		return i18n.T(lang, "bot_help")
	case lower == "/status":
		return "Le serveur est injoignable : l'état et la mémoire des index ne peuvent pas être lus. Réessaie quand le bandeau est vert."
	case lower == "/info" || strings.HasPrefix(lower, "/info "):
		return "Le serveur est injoignable : ces lectures ne peuvent pas être faites."
	case isDiagQuery(msg):
		return "Diagnostic : le serveur est injoignable. Vérifie l'adresse dans Paramètres."
	case lower == "/claim" || strings.HasPrefix(lower, "/claim "):
		return "Le serveur est injoignable : le rôle de modérateur ne peut pas être pris tant que le bandeau n'est pas vert."
	default:
		return "Bot local (Ollama non joignable). Essaie /help."
	}
}

// isDiagQuery reports the connection diagnostic command.
// A free-text question, even one that asks why, stays a question for the assistant.
func isDiagQuery(msg string) bool {
	return strings.ToLower(strings.TrimSpace(msg)) == "/diag"
}

// localDiag adds the latency this client can measure and the links it holds.
// commandRTT is the round trip of this /diag call. Zero means the server did not answer.
func (c *Client) localDiag(commandRTT time.Duration) string {
	c.mu.RLock()
	probe := c.serverLatency
	direct, relay := 0, 0
	seen := map[string]bool{}
	for id := range c.conns {
		if c.relayMode[id] {
			relay++
		} else {
			direct++
		}
		seen[id] = true
	}
	for id, on := range c.relayMode {
		if on && !seen[id] {
			relay++
		}
	}
	c.mu.RUnlock()
	var b strings.Builder
	if commandRTT > 0 {
		fmt.Fprintf(&b, "Latence de la commande : %d ms.\n", commandRTT.Milliseconds())
	} else {
		b.WriteString("Latence de la commande : serveur injoignable.\n")
	}
	if probe > 0 {
		fmt.Fprintf(&b, "Latence du dernier contrôle serveur : %d ms.\n", probe.Milliseconds())
	} else {
		b.WriteString("Latence du dernier contrôle serveur : inconnue.\n")
	}
	fmt.Fprintf(&b, "Liaisons : %d directe(s), %d en relais.", direct, relay)
	return b.String()
}

// claimTarget reports whether msg is /claim, and the community name typed after it.
func claimTarget(msg string) (name string, isClaim bool) {
	trimmed := strings.TrimSpace(msg)
	lower := strings.ToLower(trimmed)
	if lower == "/claim" {
		return "", true
	}
	if strings.HasPrefix(lower, "/claim ") {
		return strings.TrimSpace(trimmed[len("/claim"):]), true
	}
	return "", false
}

func (c *Client) signalLoop() {
	tick := time.NewTicker(15 * time.Second)
	slow := time.NewTicker(8 * time.Minute)
	defer tick.Stop()
	defer slow.Stop()
	for {
		select {
		case <-tick.C:
			// With the presence flag, this tick only reads communities that
			// have something queued. Without it, every community is read.
			c.pollSignals(true)
		case <-slow.C:
			if c.signalHintsSeen() {
				c.pollSignals(false)
			}
		}
	}
}

// localUIAddr is the loopback address of the web interface.
const localUIAddr = "127.0.0.1:1337"

// launchBrowser starts the system opener. Tests replace it so they do not
// start a real browser.
var launchBrowser = openBrowser

// uiURL is the address of the local web interface.
// The access token is included when one has been stored.
func (c *Client) uiURL() string {
	c.mu.RLock()
	token := c.config.UIToken
	c.mu.RUnlock()
	if token == "" {
		return "http://" + localUIAddr + "/"
	}
	return "http://" + localUIAddr + "/?token=" + token
}

// openLocalUI opens the local web interface from the Windows or macOS tray menu.
// The log line names the action and omits the access token.
func (c *Client) openLocalUI() {
	log.Println("open UI")
	launchBrowser(c.uiURL())
}

// openBrowser asks the operating system to open url in the default browser.
// A missing opener is ignored: the address stays in the log and in f2f-ui.url.
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux", "freebsd":
		cmd = exec.Command("xdg-open", url)
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return
	}
	cmd.Stdout = nil
	cmd.Stderr = nil
	_ = cmd.Start() // best effort
}

func main() {
	daemon := flag.Bool("daemon", false, "run in background with tray icon")
	flag.Parse()

	c, err := NewClient()
	if err != nil {
		log.Fatal(err)
	}

	if err := c.loadConfig(); err != nil && !os.IsNotExist(err) {
		log.Printf("load config: %v", err)
	}
	c.loadProfiles()
	if err := c.loadChatOutbox(); err != nil {
		log.Printf("load pending chat messages: %v", err)
	}
	c.ensureDownloadDir()

	args := flag.Args()
	if len(args) >= 2 {
		c.addCommunity(args[0], args[1])
		log.Printf("joined community %s", args[0])
	}

	c.fetchClientPorts()
	if err := c.startListener(); err != nil {
		log.Fatal(err)
	}
	c.logStartupConfig()
	log.Printf("listener OK, starting UI...")

	// UI first — never block on indexing or server contact before the user can see the URL
	mux := http.NewServeMux()
	mux.HandleFunc("/", c.handleUI)
	mux.HandleFunc("/config", c.handleUI)
	mux.HandleFunc("/chat", c.handleUI)
	mux.HandleFunc("/wall", c.handleUI)
	mux.HandleFunc("/wall-delete", c.handleUI)
	mux.HandleFunc("/wall-ignore", c.handleUI)
	mux.HandleFunc("/wall-react", c.handleUI)
	mux.HandleFunc("/wall-report", c.handleUI)
	mux.HandleFunc("/send", c.handleUI)
	mux.HandleFunc("/files", c.handleUI)
	mux.HandleFunc("/manual", c.handleUI)
	mux.HandleFunc("/search", c.handleUI)
	mux.HandleFunc("/search-results", c.handleUI)
	mux.HandleFunc("/downloads", c.handleUI)
	mux.HandleFunc("/download", c.handleUI)
	mux.HandleFunc("/download-control", c.handleUI)
	mux.HandleFunc("/open-location", c.handleUI)
	mux.HandleFunc("/add-community", c.handleUI)
	mux.HandleFunc("/add-dir", c.handleUI)
	mux.HandleFunc("/download-dir", c.handleUI)
	mux.HandleFunc("/connect", c.handleUI)
	mux.HandleFunc("/status", c.handleUI)
	mux.HandleFunc("/invite-file", c.handleUI)
	mux.HandleFunc("/import-invite", c.handleUI)
	mux.HandleFunc("/mute", c.handleUI)
	mux.HandleFunc("/settings", c.handleUI)
	mux.HandleFunc("/nickname", c.handleUI)
	mux.HandleFunc("/index-pause", c.handleUI)
	mux.HandleFunc("/set-server", c.handleUI)
	mux.HandleFunc("/set-language", c.handleUI)
	mux.HandleFunc("/upload-template", c.handleUI)
	mux.HandleFunc("/set-template", c.handleUI)
	mux.HandleFunc("/templates", c.handleUI)
	mux.HandleFunc("/template-preview", c.handleUI)
	mux.HandleFunc("/template-ignore", c.handleUI)
	mux.HandleFunc("/git-update", c.handleUI)
	mux.HandleFunc("/git-auto", c.handleUI)
	mux.HandleFunc("/backup-offer", c.handleUI)
	mux.HandleFunc("/backup-request", c.handleUI)
	mux.HandleFunc("/server-info", c.handleUI)
	mux.HandleFunc("/avatar", c.handleUI)
	mux.HandleFunc("/prepare-image", c.handleUI)
	mux.HandleFunc("/wall-older", c.handleUI)
	mux.HandleFunc("/bot", c.handleUI)
	mux.HandleFunc("/mod", c.handleUI)
	mux.HandleFunc("/leave", c.handleUI)
	mux.HandleFunc("/hook", c.handleUI)
	mux.HandleFunc("/mod-policy", c.handleUI)
	mux.HandleFunc("/wall-post", c.handleUI)
	mux.HandleFunc("/word-filter", c.handleUI)
	mux.HandleFunc("/terms-accept", c.handleUI)
	mux.HandleFunc("/transfer", c.handleUI)

	c.ensureUIToken()
	uiURL := c.uiURL()

	// Write next to the binary so it's easy to find
	urlPath := statePath("f2f-ui.url")
	if err := os.WriteFile(urlPath, []byte(uiURL+"\n"), 0600); err != nil {
		log.Printf("warning: cannot write %s: %v", urlPath, err)
	} else {
		log.Printf("URL écrite dans %s", urlPath)
	}

	log.Printf("========================================")
	log.Printf("UI web : %s", uiURL)
	log.Printf("========================================")
	log.Printf("peer_id=%s", c.identity.ID)

	uiLn, err := net.Listen("tcp", localUIAddr)
	if err != nil {
		log.Fatalf("cannot bind UI on %s: %v (port déjà utilisé ?)", localUIAddr, err)
	}
	// Local walls must be in memory before the first sync, otherwise an empty
	// server answer is all the interface has.
	c.loadWalls()

	go http.Serve(uiLn, mux)

	if len(c.config.Communities) == 0 {
		openBrowser(uiURL)
	}

	// Background work after UI is up
	go c.gitAutoLoop()
	go c.heartbeatLoop()
	go c.signalLoop()
	go c.peerEventLoop()
	go c.watchSharedDirs()
	if c.loadIndex() {
		go c.pushIndexesAtStart()
	} else if !c.indexPaused.Load() {
		go c.reindex()
	}

	if *daemon {
		runTray(c)
	} else {
		select {}
	}
}
