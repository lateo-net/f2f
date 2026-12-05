package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"f2f/internal/client"
	"f2f/internal/files"
	"f2f/internal/index"
	"f2f/internal/invite"
	"f2f/internal/protocol"
	"f2f/internal/session"
	"f2f/internal/i18n"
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
	ServerURL    string            `json:"server_url"`
	Communities  []CommunityConfig `json:"communities"`
	SharedDirs   []SharedDir       `json:"shared_dirs"`
	ListenAddr   string            `json:"listen_addr"`
	RecentPeers  map[string]string `json:"recent_peers"`
	Avatar                string `json:"avatar"`
	BotAutoDeleteReported bool   `json:"bot_auto_delete_reported"`
	UIToken               string `json:"ui_token"`
	MaxFileSize           int64  `json:"max_file_size"`
	RateLimitGlobal       int64  `json:"rate_limit_global"`
	RateLimitPerPeer      int64  `json:"rate_limit_per_peer"`
	IndexPollSeconds      int    `json:"index_poll_seconds"`
	Language              string `json:"language"`
	TemplateID            string `json:"template_id"`
	// Experimental distributed backup
	BackupOffers []BackupOffer `json:"backup_offers,omitempty"`
	BackupJobs   []BackupJob   `json:"backup_jobs,omitempty"`
}

// Client is the main f2f peer.
// It maintains presence, P2P connections, file transfers (including multi-source
// with automatic source switching and peer scoring), chat/wall, and a local web UI.
type Client struct {
	mu       sync.RWMutex
	identity *protocol.PeerIdentity
	config   Config
	peers    map[string][]PeerView
	conns     map[string]*session.SecureConn
	relayMode map[string]bool
	muted     map[string]bool
	chat      map[string][]ChatMsg
	wall     map[string][]ChatMsg
	fileIdx      map[string]files.FileMeta
	trigramIdx   map[string][]string // trigram -> file names
	downloads    map[string]*Download
	searchResults map[string][]SearchHit
	peerScores    map[string]int64
	rateGlobal    *rate.Limiter
	ratePerPeer   map[string]*rate.Limiter
	ln            net.Listener
}

type Download struct {
	Name     string `json:"name"`
	PeerID   string `json:"peer_id"`
	Offset   int64  `json:"offset"`
	Total    int64  `json:"total"`
	Speed    int64  `json:"speed"` // bytes/s (approx)
	Status   string `json:"status"` // "active", "paused", "done", "error"
	Path     string `json:"path"`
	Started  int64  `json:"started"`
	LastData int64  `json:"last_data"`
}

type SearchHit struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Hash   string `json:"hash"`
	PeerID string `json:"peer_id"`
}

type ChatMsg struct {
	From     string `json:"from"`
	Text     string `json:"text"`
	TS       int64  `json:"ts"`
	PM       bool   `json:"pm"`
	Reported bool   `json:"reported,omitempty"`
	Reports  int    `json:"reports,omitempty"`
}

type PeerView struct {
	PeerID    string `json:"peer_id"`
	Endpoint  string `json:"endpoint"`
	LastSeen  int64  `json:"last_seen"`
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
			ListenAddr:  "0.0.0.0:0",
			RecentPeers: make(map[string]string),
			MaxFileSize: 50 * 1024 * 1024,
			Language:    "fr_FR",
		},
		peers: make(map[string][]PeerView),
		conns:     make(map[string]*session.SecureConn),
		relayMode: make(map[string]bool),
		muted:     make(map[string]bool),
		chat:      make(map[string][]ChatMsg),
		wall:    make(map[string][]ChatMsg),
		fileIdx:      make(map[string]files.FileMeta),
		trigramIdx:   make(map[string][]string),
		downloads:    make(map[string]*Download),
		searchResults: make(map[string][]SearchHit),
		peerScores:    make(map[string]int64),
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
	return os.WriteFile("f2f-index.json", b, 0600)
}

// loadIndex restores the local file index from disk.
// Returns false if the cache is missing or invalid.
func (c *Client) loadIndex() bool {
	b, err := os.ReadFile("f2f-index.json")
	if err != nil {
		return false
	}
	var idx map[string]files.FileMeta
	if err := json.Unmarshal(b, &idx); err != nil {
		return false
	}
	c.mu.Lock()
	c.fileIdx = idx
	if len(idx) >= 20000 {
		c.trigramIdx = make(map[string][]string)
		for name := range idx {
			c.updateTrigram(name)
		}
	}
	c.mu.Unlock()
	log.Printf("loaded %d files from local index cache", len(idx))
	return true
}

// reindexIncremental updates the index only for new, modified, or deleted files.
func (c *Client) reindexIncremental() {
	c.mu.RLock()
	dirs := append([]SharedDir(nil), c.config.SharedDirs...)
	old := make(map[string]files.FileMeta, len(c.fileIdx))
	for k, v := range c.fileIdx {
		old[k] = v
	}
	c.mu.RUnlock()

	seen := make(map[string]bool)
	changed := false

	for _, sd := range dirs {
		filepath.Walk(sd.Path, func(path string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() {
				if info != nil && info.IsDir() && strings.HasPrefix(info.Name(), ".") && path != sd.Path {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(info.Name(), ".") {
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
}

func (c *Client) reindex() {
	c.mu.Lock()
	c.fileIdx = make(map[string]files.FileMeta)
	dirs := append([]SharedDir(nil), c.config.SharedDirs...)
	c.mu.Unlock()

	if len(dirs) == 0 {
		return
	}

	type result struct {
		metas []files.FileMeta
		err   error
		path  string
		comm  string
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
				metas, err := files.IndexDir(sd.Path)
				results <- result{metas, err, sd.Path, sd.Community}
			}
		}()
	}

	for _, sd := range dirs {
		jobs <- sd
	}
	close(jobs)
	wg.Wait()
	close(results)

	for r := range results {
		if r.err != nil {
			log.Printf("index %s: %v", r.path, r.err)
			continue
		}
		c.mu.Lock()
		for _, m := range r.metas {
			m.Community = r.comm
			c.fileIdx[m.Name] = m
			c.updateTrigram(m.Name)
		}
		c.mu.Unlock()
		log.Printf("indexed %d files from %s (community=%s)", len(r.metas), r.path, r.comm)
	}
	c.saveIndex()
}

func (c *Client) saveConfig() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	b, err := json.MarshalIndent(c.config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile("f2f-config.json", b, 0600)
}

func (c *Client) loadConfig() error {
	b, err := os.ReadFile("f2f-config.json")
	if err != nil {
		return err // missing is ok
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	c.mu.Lock()
	// recompute IDs
	for i := range cfg.Communities {
		cfg.Communities[i].ID = protocol.CommunityID(cfg.Communities[i].Name, cfg.Communities[i].Secret)
	}
	if cfg.RecentPeers == nil {
		cfg.RecentPeers = make(map[string]string)
	}
	c.config = cfg
	c.mu.Unlock()
	return nil
}

func validateSecret(secret string) error {
	if len([]rune(secret)) < 18 {
		return fmt.Errorf("secret trop court (minimum 18 caractères)")
	}
	// Passphrases with spaces are encouraged and accepted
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
	// Digits optional for long passphrases, but recommended
	if !hasDigit && len([]rune(secret)) < 24 {
		return fmt.Errorf("ajoute des chiffres ou allonge la passphrase (24+ caractères)")
	}
	return nil
}

func solvePoW(challenge string, difficulty int) string {
	// simple sequential search; difficulty 18 can take 10-30s
	var nonce uint64
	for {
		nonce++
		h := sha256.Sum256([]byte(challenge + fmt.Sprintf("%d", nonce)))
		ok := true
		for i := 0; i < difficulty/8; i++ {
			if h[i] != 0 {
				ok = false
				break
			}
		}
		if ok && (difficulty%8 == 0 || h[difficulty/8]>>(8-difficulty%8) == 0) {
			return fmt.Sprintf("%d", nonce)
		}
		if nonce%100000 == 0 {
			// yield occasionally
			time.Sleep(time.Millisecond)
		}
	}
}

// addCommunity validates the secret, solves PoW, and registers the community.
func (c *Client) addCommunity(name, secret string) error {
	if err := validateSecret(secret); err != nil {
		return err
	}
	// Ask server to approve (server also validates and discards the secret)
	challenge := fmt.Sprintf("%d-%s", time.Now().UnixNano(), name)
	log.Printf("solving PoW for community %s (this may take a while)...", name)
	nonce := solvePoW(challenge, 18)
	log.Printf("PoW solved")
	body := map[string]string{"name": name, "secret": secret}
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", c.config.ServerURL+"/v1/community/create", bytes.NewReader(b))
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
	cid := protocol.CommunityID(name, secret)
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

// offerBackup (experimental) declares how much space this peer offers for community backups.
func (c *Client) offerBackup(community string, quotaGB int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, o := range c.config.BackupOffers {
		if o.Community == community {
			c.config.BackupOffers[i].QuotaGB = quotaGB
			c.saveConfig()
			return
		}
	}
	c.config.BackupOffers = append(c.config.BackupOffers, BackupOffer{
		Community: community,
		QuotaGB:   quotaGB,
	})
	c.saveConfig()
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

func (c *Client) addSharedDir(path, community string) {
	c.mu.Lock()
	c.config.SharedDirs = append(c.config.SharedDirs, SharedDir{
		Path:      path,
		Community: community, // empty = all
	})
	c.mu.Unlock()
	c.saveConfig()
	c.reindex()
	c.pushIndexes() // push only when a directory is explicitly added
}

// applyRateLimit waits according to global and per-peer limits.
func (c *Client) applyRateLimit(peerID string, n int) {
	if n <= 0 {
		return
	}
	c.mu.Lock()
	if c.config.RateLimitGlobal > 0 && c.rateGlobal == nil {
		c.rateGlobal = rate.NewLimiter(rate.Limit(c.config.RateLimitGlobal), int(c.config.RateLimitGlobal))
	}
	if c.config.RateLimitPerPeer > 0 {
		if _, ok := c.ratePerPeer[peerID]; !ok {
			c.ratePerPeer[peerID] = rate.NewLimiter(rate.Limit(c.config.RateLimitPerPeer), int(c.config.RateLimitPerPeer))
		}
	}
	g := c.rateGlobal
	p := c.ratePerPeer[peerID]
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
	ln, err := net.Listen("tcp", c.config.ListenAddr)
	if err != nil {
		return err
	}
	c.ln = ln
	c.config.ListenAddr = ln.Addr().String()
	log.Printf("P2P listener on %s", c.config.ListenAddr)
	go c.acceptLoop()
	return nil
}

func (c *Client) acceptLoop() {
	for {
		conn, err := c.ln.Accept()
		if err != nil {
			log.Printf("accept error: %v", err)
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
	c.mu.Unlock()
	go c.resumePending()
	c.messageLoop(sec, peerID, communityID)
}

func (c *Client) messageLoop(sec *session.SecureConn, remotePeer, communityID string) {
	defer func() {
		sec.Close()
		c.mu.Lock()
		delete(c.conns, remotePeer)
		// mark downloads from this peer as interrupted
		for _, dl := range c.downloads {
			if dl.PeerID == remotePeer && dl.Status == "active" {
				dl.Status = "interrupted"
			}
		}
		c.mu.Unlock()
		log.Printf("connection to %s closed, will retry via refresh", remotePeer[:8])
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

func defaultAvatar() string {
	return "data:image/svg+xml," + url.QueryEscape(`<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64">
  <circle cx="32" cy="32" r="30" fill="#4a90d9"/>
  <circle cx="32" cy="26" r="10" fill="#fff"/>
  <ellipse cx="32" cy="48" rx="16" ry="10" fill="#fff"/>
</svg>`)
}

func sanitize(text string) string {
	// strip control chars and limit length to prevent injection
	var b strings.Builder
	for _, r := range text {
		if r == '\n' || r == '\r' || r == '\t' || (r >= 32 && r != 127) {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) > 2000 {
		s = s[:2000]
	}
	return strings.TrimSpace(s)
}

func (c *Client) handleMessage(from, communityID string, raw []byte) {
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

func (c *Client) handleChat(from, communityID string, raw []byte) {
	text := string(raw)
	pm := false
	if len(text) > 3 && text[:3] == "PM " {
		pm = true
		text = text[3:]
	} else if len(text) > 5 && text[:5] == "CHAT " {
		text = text[5:]
	}
	c.mu.Lock()
	c.chat[communityID] = append(c.chat[communityID], ChatMsg{
		From: from,
		Text: text,
		TS:   time.Now().Unix(),
		PM:   pm,
	})
	// keep last 200 messages for live chat
	if len(c.chat[communityID]) > 200 {
		c.chat[communityID] = c.chat[communityID][len(c.chat[communityID])-200:]
	}
	c.mu.Unlock()
	kind := "live"
	if pm {
		kind = "pm"
	}
	log.Printf("%s from %s [%s]: %s", kind, from[:8], communityID[:8], text)
}

func (c *Client) handleWall(from, communityID string, raw []byte) {
	text := string(raw)
	if len(text) > 5 && text[:5] == "WALL " {
		text = text[5:]
	}
	msg := ChatMsg{
		From: from,
		Text: text,
		TS:   time.Now().Unix(),
		PM:   false,
	}
	c.mu.Lock()
	c.wall[communityID] = append(c.wall[communityID], msg)
	// keep last 2000 on the permanent wall
	if len(c.wall[communityID]) > 2000 {
		c.wall[communityID] = c.wall[communityID][len(c.wall[communityID])-2000:]
	}
	c.mu.Unlock()
	// push encrypted to server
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
	log.Printf("wall from %s [%s]: %s", from[:8], communityID[:8], text)
}

func (c *Client) postWall(communityID, text string) {
	msg := []byte("WALL " + text)
	c.mu.RLock()
	conns := make(map[string]*session.SecureConn, len(c.conns))
	for k, v := range c.conns {
		conns[k] = v
	}
	c.mu.RUnlock()

	for _, sec := range conns {
		sec.WriteMessage(msg)
	}

	// store locally too
	c.mu.Lock()
	c.wall[communityID] = append(c.wall[communityID], ChatMsg{
		From: c.identity.ID,
		Text: text,
		TS:   time.Now().Unix(),
		PM:   false,
	})
	c.mu.Unlock()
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
}

func (c *Client) wallPath(communityID string) string {
	return filepath.Join("walls", communityID+".json")
}

func (c *Client) syncWall(communityID, secret string, offset int) {
	url := fmt.Sprintf("%s/v1/wall?community_id=%s&offset=%d&limit=50", c.config.ServerURL, communityID, offset)
	resp, err := http.Get(url)
	if err != nil || resp.StatusCode != 200 {
		return
	}
	var out struct {
		Blob   string
		Offset int
		Limit  int
	}
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if out.Blob == "" {
		return
	}
	blob, _ := base64.StdEncoding.DecodeString(out.Blob)
	var all []ChatMsg
	if err := index.DecryptWall(secret, blob, &all); err != nil {
		return
	}
	// progressive: keep only the requested window on first load, append older on scroll
	c.mu.Lock()
	if offset == 0 {
		// initial: most recent
		start := len(all) - 50
		if start < 0 {
			start = 0
		}
		c.wall[communityID] = all[start:]
	} else {
		// prepend older messages
		end := len(all) - offset
		if end < 0 {
			end = 0
		}
		start := end - 50
		if start < 0 {
			start = 0
		}
		older := all[start:end]
		c.wall[communityID] = append(older, c.wall[communityID]...)
	}
	c.mu.Unlock()
}

func (c *Client) reportWallMessage(communityID string, ts int64) {
	c.mu.Lock()
	for i, m := range c.wall[communityID] {
		if m.TS == ts {
			c.wall[communityID][i].Reported = true
			c.wall[communityID][i].Reports++
			break
		}
	}
	c.mu.Unlock()
	var secret string
	c.mu.RLock()
	for _, comm := range c.config.Communities {
		if comm.ID == communityID {
			secret = comm.Secret
			break
		}
	}
	auto := c.config.BotAutoDeleteReported
	c.mu.RUnlock()
	if secret != "" {
		c.pushWall(communityID, secret)
	}
	if auto {
		go c.botReviewReported(communityID, secret, ts)
	}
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
	body := map[string]string{
		"text":         text,
		"community_id": communityID,
		"context":      "reported_wall_message",
	}
	b, _ := json.Marshal(body)
	resp, err := http.Post(c.config.ServerURL+"/v1/moderate-text", "application/json", bytes.NewReader(b))
	if err != nil {
		log.Printf("LLM review failed: %v", err)
		return
	}
	defer resp.Body.Close()
	var out struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	log.Printf("LLM review of reported msg: action=%s reason=%s", out.Action, out.Reason)
	if out.Action == "censor" || out.Action == "ban" {
		c.deleteWallMessage(communityID, ts)
		log.Printf("bot auto-deleted reported message in %s", communityID[:8])
	}
}

func (c *Client) deleteWallMessage(communityID string, ts int64) error {
	// only creator should call this (enforced in UI + optional server check)
	c.mu.Lock()
	msgs := c.wall[communityID]
	var kept []ChatMsg
	for _, m := range msgs {
		if m.TS != ts {
			kept = append(kept, m)
		}
	}
	c.wall[communityID] = kept
	c.mu.Unlock()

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

func (c *Client) pushWall(communityID, secret string) {
	c.mu.RLock()
	msgs := append([]ChatMsg(nil), c.wall[communityID]...)
	c.mu.RUnlock()
	blob, err := index.EncryptWall(secret, msgs)
	if err != nil {
		return
	}
	ts := time.Now().Unix()
	b64 := base64.StdEncoding.EncodeToString(blob)
	sig := c.identity.Sign(communityID, c.identity.ID, ts, []byte(b64))
	body := map[string]any{
		"community_id": communityID,
		"peer_id":      c.identity.ID,
		"blob":         b64,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(c.identity.PublicKey),
	}
	jb, _ := json.Marshal(body)
	http.Post(c.config.ServerURL+"/v1/wall", "application/json", bytes.NewReader(jb))
}

func (c *Client) loadWalls() {
	os.MkdirAll("walls", 0755)
	entries, _ := os.ReadDir("walls")
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		cid := strings.TrimSuffix(e.Name(), ".json")
		b, err := os.ReadFile(filepath.Join("walls", e.Name()))
		if err != nil {
			continue
		}
		var msgs []ChatMsg
		if json.Unmarshal(b, &msgs) == nil {
			c.mu.Lock()
			c.wall[cid] = msgs
			c.mu.Unlock()
		}
	}
}

func (c *Client) broadcastChat(communityID, text string) {
	msg := []byte("CHAT " + text)
	c.mu.RLock()
	conns := make(map[string]*session.SecureConn, len(c.conns))
	for k, v := range c.conns {
		conns[k] = v
	}
	c.mu.RUnlock()

	for peerID, sec := range conns {
		if err := sec.WriteMessage(msg); err != nil {
			log.Printf("send chat to %s: %v", peerID[:8], err)
		}
	}

	c.mu.Lock()
	c.chat[communityID] = append(c.chat[communityID], ChatMsg{
		From: c.identity.ID,
		Text: text,
		TS:   time.Now().Unix(),
		PM:   false,
	})
	c.mu.Unlock()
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
	return c.sendPM(peerID, offer)
}

func (c *Client) sendPM(peerID, text string) error {
	c.mu.RLock()
	sec, ok := c.conns[peerID]
	c.mu.RUnlock()
	if !ok {
		return fmt.Errorf("no connection to %s", peerID)
	}
	return sec.WriteMessage([]byte("PM " + text))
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

func (c *Client) handleSearchResp(from string, payload []byte) {
	var resp files.SearchResp
	if err := json.Unmarshal(payload, &resp); err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// store under a generic key; UI can filter
	key := "latest"
	for _, f := range resp.Files {
		c.searchResults[key] = append(c.searchResults[key], SearchHit{
			Name:   f.Name,
			Size:   f.Size,
			Hash:   f.Hash,
			PeerID: from,
		})
	}
	// keep reasonable size
	if len(c.searchResults[key]) > 500 {
		c.searchResults[key] = c.searchResults[key][len(c.searchResults[key])-500:]
	}
	log.Printf("search results from %s: %d files", from[:8], len(resp.Files))
}

func (c *Client) startDownload(peerID, name string, total int64) {
	key := peerID + "|" + name
	partPath := filepath.Join("downloads", filepath.Base(name)+".part")
	os.MkdirAll("downloads", 0755)

	var offset int64
	if info, err := os.Stat(partPath); err == nil {
		offset = info.Size()
	}

	c.mu.Lock()
	c.downloads[key] = &Download{
		Name:    name,
		PeerID:  peerID,
		Offset:  offset,
		Total:   total,
		Status:  "active",
		Path:    partPath,
		Started: time.Now().Unix(),
	}
	c.mu.Unlock()

	req := files.GetReq{Name: name, Offset: offset}
	b, _ := files.Encode("GET", req)
	c.mu.RLock()
	sec, ok := c.conns[peerID]
	c.mu.RUnlock()
		if ok {
			c.writeLimited(peerID, sec, b)
			log.Printf("started download %s from %s at offset %d", name, peerID[:8], offset)
		}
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

func (c *Client) startMultiDownload(name string, total int64, peers []string) {
	if len(peers) == 0 {
		return
	}
	// prefer faster peers
	peers = c.sortPeersByScore(peers)
	partPath := filepath.Join("downloads", filepath.Base(name)+".part")
	os.MkdirAll("downloads", 0755)

	// simple equal split
	chunk := total / int64(len(peers))
	if chunk < 1 {
		chunk = total
	}

	for i, peerID := range peers {
		start := int64(i) * chunk
		length := chunk
		if i == len(peers)-1 {
			length = total - start // last peer takes the remainder
		}
		if length <= 0 {
			continue
		}
		key := peerID + "|" + name
		c.mu.Lock()
		c.downloads[key] = &Download{
			Name:    name,
			PeerID:  peerID,
			Offset:  start,
			Total:   total,
			Status:  "active",
			Path:    partPath,
			Started: time.Now().Unix(),
		}
		c.mu.Unlock()

		req := files.GetReq{Name: name, Offset: start, Length: length}
		b, _ := files.Encode("GET", req)
		c.mu.RLock()
		sec, ok := c.conns[peerID]
		c.mu.RUnlock()
		if ok {
			sec.WriteMessage(b)
			log.Printf("multi-source: %s [%d-%d] from %s", name, start, start+length, peerID[:8])
		}
	}
}

// searchLocal returns files matching the query.
// Uses the trigram index only when the library exceeds the threshold.
func (c *Client) searchLocal(query string) []files.FileMeta {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if query == "" {
		var all []files.FileMeta
		for _, m := range c.fileIdx {
			all = append(all, m)
		}
		return all
	}
	// Use inverted index only for large libraries
	const trigramThreshold = 20000
	if len(c.fileIdx) < trigramThreshold {
		var matches []files.FileMeta
		for name, meta := range c.fileIdx {
			if containsFold(name, query) {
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
		if n >= need && containsFold(name, query) {
			if m, ok := c.fileIdx[name]; ok {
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
	matches := c.searchLocal(req.Query)
	resp := files.SearchResp{Files: matches}
	b, _ := files.Encode("SEARCH_RESP", resp)
	c.mu.RLock()
	sec, ok := c.conns[from]
	c.mu.RUnlock()
	if ok {
		sec.WriteMessage(b)
	}
}

func (c *Client) handleGet(from string, payload []byte) {
	var req files.GetReq
	if err := json.Unmarshal(payload, &req); err != nil {
		return
	}
	c.mu.RLock()
	meta, ok := c.fileIdx[req.Name]
	c.mu.RUnlock()
	if !ok {
		return
	}
	rc, _, err := files.OpenRange(meta.Path, req.Offset, req.Length)
	if err != nil {
		return
	}
	defer rc.Close()

	buf := make([]byte, 512*1024) // 512 KiB chunks
	offset := req.Offset
	for {
		n, err := rc.Read(buf)
		if n > 0 {
			frame := files.EncodeBinaryData(req.Name, offset, buf[:n], false)
			c.mu.RLock()
			sec, ok := c.conns[from]
			c.mu.RUnlock()
			if ok {
				c.writeLimited(from, sec, frame)
			}
			offset += int64(n)
		}
		if err != nil {
			// EOF marker
			frame := files.EncodeBinaryData(req.Name, offset, nil, true)
			c.mu.RLock()
			if sec, ok := c.conns[from]; ok {
				sec.WriteMessage(frame)
			}
			c.mu.RUnlock()
			break
		}
	}
}

func (c *Client) handleBinaryData(from, name string, offset int64, data []byte, eof bool) {
	key := from + "|" + name
	c.mu.Lock()
	dl, ok := c.downloads[key]
	if !ok {
		partPath := filepath.Join("downloads", filepath.Base(name)+".part")
		os.MkdirAll("downloads", 0755)
		dl = &Download{
			Name:    name,
			PeerID:  from,
			Path:    partPath,
			Status:  "active",
			Started: time.Now().Unix(),
		}
		c.downloads[key] = dl
	}
	c.mu.Unlock()

	f, err := os.OpenFile(dl.Path, os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	if offset > 0 {
		f.Seek(offset, io.SeekStart)
	}
	if len(data) > 0 {
		f.Write(data)
		now := time.Now().Unix()
		c.mu.Lock()
		dl.Offset = offset + int64(len(data))
		if dl.LastData > 0 {
			dt := now - dl.LastData
			if dt > 0 {
				dl.Speed = int64(len(data)) / dt
			}
		}
		dl.LastData = now
		if dl.Speed > 0 {
			// update peer score (exponential moving average)
			prev := c.peerScores[from]
			if prev == 0 {
				c.peerScores[from] = dl.Speed
			} else {
				c.peerScores[from] = (prev*3 + dl.Speed) / 4
			}
		}
		c.mu.Unlock()
	}
	if eof {
		final := strings.TrimSuffix(dl.Path, ".part")
		os.Rename(dl.Path, final)
		c.mu.Lock()
		dl.Status = "done"
		dl.Path = final
		c.mu.Unlock()
		log.Printf("download complete: %s from %s", name, from[:8])
		c.notify("Téléchargement terminé", name)
	}
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

func (c *Client) watchSharedDirs() {
	interval := 300
	c.mu.RLock()
	if c.config.IndexPollSeconds > 0 {
		interval = c.config.IndexPollSeconds
	}
	c.mu.RUnlock()
	ticker := time.NewTicker(time.Duration(interval) * time.Second)
	defer ticker.Stop()
	known := make(map[string]int)
	for range ticker.C {
		c.mu.RLock()
		dirs := append([]SharedDir(nil), c.config.SharedDirs...)
		c.mu.RUnlock()
		changed := false
		for _, sd := range dirs {
			metas, err := files.IndexDir(sd.Path)
			if err != nil {
				continue
			}
			if known[sd.Path] != len(metas) {
				known[sd.Path] = len(metas)
				changed = true
			}
		}
		if changed {
			log.Println("shared directory change detected, incremental reindex")
			c.reindexIncremental()
		}
	}
}

func (c *Client) pushIndexes() {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, comm := range c.config.Communities {
		var metas []files.FileMeta
		for _, m := range c.fileIdx {
			metas = append(metas, m)
		}
		blob, err := index.EncryptFileIndex(comm.Secret, metas)
		if err != nil {
			continue
		}
		// push via a simple HTTP call (signed)
		go func(cid, secret string, b []byte) {
			// minimal signed push
			ts := time.Now().Unix()
			b64 := base64.StdEncoding.EncodeToString(b)
			sig := c.identity.Sign(cid, c.identity.ID, ts, []byte(b64))
			body := map[string]any{
				"community_id": cid,
				"peer_id":      c.identity.ID,
				"blob":         b64,
				"timestamp":    ts,
				"signature":    base64.StdEncoding.EncodeToString(sig),
				"public_key":   base64.StdEncoding.EncodeToString(c.identity.PublicKey),
			}
			jb, _ := json.Marshal(body)
			http.Post(c.config.ServerURL+"/v1/index", "application/json", bytes.NewReader(jb))
		}(comm.ID, comm.Secret, blob)
	}
}

func (c *Client) heartbeatLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	// initial
	c.sendAllPresence()
	for range ticker.C {
		c.sendAllPresence()
		c.refreshPeers()
		// sync walls
		c.mu.RLock()
		comms := append([]CommunityConfig(nil), c.config.Communities...)
		c.mu.RUnlock()
		for _, comm := range comms {
			c.syncWall(comm.ID, comm.Secret, 0)
		}
	}
}

func (c *Client) sendAllPresence() {
	c.mu.RLock()
	defer c.mu.RUnlock()
	endpoint := c.config.ListenAddr
	for _, comm := range c.config.Communities {
		if err := client.SendPresence(c.config.ServerURL, comm.ID, endpoint, c.identity); err != nil {
			log.Printf("presence %s: %v (will retry next tick)", comm.Name, err)
		}
	}
}

func (c *Client) refreshPeers() {
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	c.mu.RUnlock()

	for _, comm := range comms {
		list, err := client.FetchPeers(server, comm.ID, c.identity)
		if err != nil {
			log.Printf("fetch peers %s: %v (server may be unreachable, continuing)", comm.Name, err)
			continue
		}
		var views []PeerView
		for _, p := range list {
			views = append(views, PeerView{
				PeerID:   p.PeerID,
				Endpoint: p.Endpoint,
				LastSeen: p.LastSeen,
			})
		}
		c.mu.Lock()
		c.peers[comm.ID] = views
		// remember recent endpoints
		for _, p := range views {
			c.config.RecentPeers[p.PeerID] = p.Endpoint
		}
		c.mu.Unlock()
		c.saveConfig()
		log.Printf("community %s: %d peers", comm.Name, len(views))
	}
	c.resumePending()
	c.reassignStalled()
}

func (c *Client) reassignStalled() {
	now := time.Now().Unix()
	c.mu.Lock()
	defer c.mu.Unlock()

	// collect currently connected peers
	var connected []string
	for id := range c.conns {
		connected = append(connected, id)
	}
	if len(connected) == 0 {
		return
	}

	for key, dl := range c.downloads {
		if dl.Status != "active" && dl.Status != "interrupted" {
			continue
		}
		// stalled if no data for > 45s or peer no longer connected
		_, stillConnected := c.conns[dl.PeerID]
		stalled := !stillConnected || (dl.LastData > 0 && now-dl.LastData > 45)
		if !stalled {
			continue
		}

		// find the fastest other peer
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

		// reassign remaining range
		old := dl.PeerID
		remainingStart := dl.Offset
		remainingLen := dl.Total - remainingStart
		if remainingLen <= 0 {
			continue
		}

		delete(c.downloads, key)
		newKey := newPeer + "|" + dl.Name
		dl.PeerID = newPeer
		dl.Status = "active"
		dl.LastData = now
		c.downloads[newKey] = dl

		req := files.GetReq{Name: dl.Name, Offset: remainingStart, Length: remainingLen}
		b, _ := files.Encode("GET", req)
		if sec, ok := c.conns[newPeer]; ok {
			sec.WriteMessage(b)
			log.Printf("reassigned %s [%d..] from %s → %s", dl.Name, remainingStart, old[:8], newPeer[:8])
		}
	}
}

func (c *Client) resumePending() {
	c.mu.RLock()
	var pending []*Download
	for _, dl := range c.downloads {
		if dl.Status != "done" && dl.Status != "active" {
			pending = append(pending, dl)
		}
	}
	// also check active ones that have been silent for > 60s
	now := time.Now().Unix()
	for _, dl := range c.downloads {
		if dl.Status == "active" && now-dl.LastData > 60 {
			pending = append(pending, dl)
		}
	}
	c.mu.RUnlock()

	for _, dl := range pending {
		// is the peer currently known / connected?
		c.mu.RLock()
		_, connected := c.conns[dl.PeerID]
		online := false
		for _, peers := range c.peers {
			for _, p := range peers {
				if p.PeerID == dl.PeerID {
					online = true
					break
				}
			}
		}
		c.mu.RUnlock()

		if connected || online {
			log.Printf("auto-resuming %s from %s (offset %d)", dl.Name, dl.PeerID[:8], dl.Offset)
			c.mu.Lock()
			dl.Status = "active"
			c.mu.Unlock()
			c.startDownload(dl.PeerID, dl.Name, dl.Total)
		}
	}
}

func (c *Client) ensureUIToken() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.config.UIToken == "" {
		b := make([]byte, 16)
		rand.Read(b)
		c.config.UIToken = fmt.Sprintf("%x", b)
		c.saveConfig()
	}
}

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
	if got != token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

func (c *Client) handleUI(w http.ResponseWriter, r *http.Request) {
	if !c.checkUIAuth(w, r) {
		return
	}
	switch r.URL.Path {
	case "/":
		c.mu.RLock()
		defer c.mu.RUnlock()
		lang := c.config.Language
		if lang == "" {
			lang = "fr_FR"
		}
		// load selected template CSS
		var extraCSS string
		if c.config.TemplateID != "" {
			if resp, err := http.Get(c.config.ServerURL + "/v1/template?id=" + c.config.TemplateID); err == nil {
				defer resp.Body.Close()
				var tpl struct{ CSS string `json:"css"` }
				json.NewDecoder(resp.Body).Decode(&tpl)
				extraCSS = tpl.CSS
			}
		}
		t := func(k string) string { return i18n.T(lang, k) }
		sel := func(l string) string {
			if l == lang {
				return " selected"
			}
			return ""
		}
		fmt.Fprintf(w, `<html><head>
<meta charset="utf-8">
<title>%s</title>
<style>
body { font-family: system-ui, sans-serif; max-width: 800px; margin: 2rem auto; padding: 0 1rem; background: #f8f9fa; }
h1 { color: #1a1a1a; }
section { background: white; padding: 1rem; margin: 1rem 0; border-radius: 8px; box-shadow: 0 1px 3px rgba(0,0,0,.1); }
input, button { padding: .4rem .6rem; margin: .2rem; }
button { background: #0066cc; color: white; border: none; border-radius: 4px; cursor: pointer; }
button:hover { background: #0052a3; }
.peer { font-family: monospace; font-size: .9em; position: relative; }
.peer .info { display: none; position: absolute; left: 0; top: 1.4em; background: #333; color: white; padding: .4rem .6rem; border-radius: 4px; font-size: .8em; white-space: nowrap; z-index: 10; }
.peer:hover .info { display: block; }
</style>
<style id="template-css">%s</style>
</head><body>
<h1>%s</h1>
<section>
<h2>%s</h2>
<form onsubmit="event.preventDefault(); fetch('/set-server',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({url:this.url.value})}).then(()=>location.reload())">
<input name="url" value="%s" style="width:300px">
<button>%s</button>
</form>
</section>
<p><strong>%s</strong> <span class="peer">%s</span></p>
<p><strong>%s</strong> %s</p>
</section>
<section>
<h2>%s</h2>
<form onsubmit="event.preventDefault(); fetch('/set-language',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({language:this.lang.value})}).then(()=>location.reload())">
<select name="lang">
<option value="fr_FR"%s>Français</option>
<option value="en_US"%s>English</option>
</select>
<button>%s</button>
</form>
</section>
<section>
<h2>%s</h2>
<form onsubmit="event.preventDefault(); fetch('/set-template',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:this.tid.value})}).then(()=>location.reload())">
<select name="tid">
<option value="">%s</option>
</select>
<button>%s</button>
</form>
<form onsubmit="event.preventDefault(); const f=this.archive.files[0]; if(!f) return; const fd=new FormData(); fd.append('archive', f); fd.append('name', this.tname.value); fetch('/upload-template',{method:'POST',body:fd}).then(r=>r.text()).then(t=>alert(t)).then(()=>location.reload())">
<input name="tname" placeholder="nom du template" required>
<input type="file" name="archive" accept=".zip" required>
<button>Uploader une archive</button>
</form>
<p style="font-size:.85em;color:#666">Archive .zip contenant index.html et/ou style.css. Templates globaux (non liés à une communauté).</p>
</section>
<section>
<h2>%s</h2>
<ul>`, t("title"), extraCSS, t("title"), t("server"), c.config.ServerURL, t("update_server"), t("listen"), c.config.ListenAddr, t("server"), c.config.ServerURL, t("language"), sel("fr_FR"), sel("en_US"), t("save"), t("template"), t("default_template"), t("save"), t("communities"))
		for _, comm := range c.config.Communities {
			fmt.Fprintf(w, `<li>%s (%s)
<button onclick="invite('%s','%s')">Inviter</button></li>`,
				comm.Name, comm.ID[:8], comm.Name, comm.Secret)
		}
		fmt.Fprint(w, `</ul>
</section>
<section>
<h2>Backup distribué <small style="color:#c60">(expérimental)</small></h2>
<form onsubmit="event.preventDefault(); fetch('/backup-offer',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({community:this.c.value,quota_gb:parseInt(this.q.value)})}).then(()=>alert('offre enregistrée'))">
<input name="c" placeholder="communauté">
<input name="q" type="number" placeholder="Go offerts" style="width:80px">
<button>Offrir de l’espace</button>
</form>
<form onsubmit="event.preventDefault(); fetch('/backup-request',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({path:this.p.value,community:this.c.value})}).then(r=>r.text()).then(t=>alert(t))">
<input name="p" placeholder="/chemin/à/sauvegarder">
<input name="c" placeholder="communauté">
<button>Demander une sauvegarde</button>
</form>
<p style="font-size:.85em;color:#666">Les répertoires partagés ne peuvent pas être sauvegardés. Fonctionnalité expérimentale.</p>
</section>
<p id="mode">Direct P2P</p>
</section>`)
		for cid, list := range c.peers {
			fmt.Fprintf(w, "<h3>%s</h3><ul>", cid[:8])
			// Bot always first, visually separated
			fmt.Fprintf(w, `<li class="peer bot">
<img src="data:image/svg+xml,%%3Csvg xmlns='http://www.w3.org/2000/svg' width='32' height='32'%%3E%%3Ccircle cx='16' cy='16' r='14' fill='%%23666'/%%3E%%3Ctext x='16' y='21' text-anchor='middle' fill='white' font-size='14'%%3E🤖%%3C/text%%3E%%3C/svg%%3E" width="32" height="32" style="vertical-align:middle;border-radius:50%%">
<strong>Bot</strong> <span style="color:#666">(assistant permanent)</span>
</li><hr style="border:none;border-top:1px solid #ddd;margin:4px 0">`)
			for _, p := range list {
				ago := time.Now().Unix() - p.LastSeen
				av := defaultAvatar()
				if c.config.Avatar != "" && p.PeerID == c.identity.ID {
					av = c.config.Avatar
				}
				fmt.Fprintf(w, `<li class="peer">
<img src="%s" width="32" height="32" style="vertical-align:middle;border-radius:50%%">
%s @ %s
<span class="info">ID: %s<br>Endpoint: %s<br>Vu il y a %ds</span>
<button onclick="connect('%s','%s')">Connect</button>
<button onclick="mod('%s','%s','silence')">Silence</button>
<button onclick="mod('%s','%s','kick')">Kick</button>
<button onclick="mod('%s','%s','ban')">Ban</button>
<button onclick="mute('%s')">Mute</button></li>`,
					av, p.PeerID[:8], p.Endpoint, p.PeerID, p.Endpoint, ago, cid, p.PeerID, cid, p.PeerID, cid, p.PeerID, cid, p.PeerID, p.PeerID)
			}
			fmt.Fprint(w, "</ul>")
		}
		fmt.Fprint(w, `</section>
<section>
<h2>Avatar</h2>
<form onsubmit="event.preventDefault(); const f=this.file.files[0]; if(!f)return; const r=new FileReader(); r.onload=()=>fetch('/avatar',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({data:r.result})}).then(()=>location.reload()); r.readAsDataURL(f);">
<input type="file" name="file" accept="image/*">
<button>Upload avatar</button>
</form>
<p style="font-size:.85em;color:#666">Visible dans la liste des pairs. Le bot a son propre avatar.</p>
<form onsubmit="event.preventDefault(); fetch('/settings',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({max_file_size:parseInt(this.max.value)})}).then(()=>alert('saved'))">
<label>Max private file size (MiB): <input name="max" type="number" value="50" style="width:80px"></label>
<button>Save</button>
</form>
<p style="font-size:.85em;color:#666">Les fichiers privés plus gros seront rejetés. Les images dans le chat/mur sont validées par le serveur (magic bytes).</p>
<input type="file" accept=".f2finvite,application/json" onchange="importInvite(this.files[0])">
<p style="font-size:.85em;color:#666">Fichier .f2finvite reçu d’un ami. Vérifie le contenu avant d’importer.</p>
<form onsubmit="event.preventDefault(); const btn=this.querySelector('button'); const status=document.getElementById('powstatus'); btn.disabled=true; status.textContent='Vérification...'; fetch('/server-info').then(r=>r.json()).then(info=>{ if(!info.allow_create){ status.textContent='Création de communautés interdite par l’admin'; btn.disabled=false; return; } status.textContent='Calcul du proof-of-work en cours...'; return fetch('/add-community',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({name:this.name.value,secret:this.secret.value})}); }).then(r=>{ if(!r) return; btn.disabled=false; if(!r.ok) return r.text().then(t=>{status.textContent='Erreur: '+t;}); status.textContent='Communauté créée !'; setTimeout(()=>location.reload(),800); })">
<input name="name" placeholder="name" required>
<input name="secret" placeholder="secret" required>
<button>Add</button>
<span id="powstatus" style="margin-left:8px;color:#666"></span>
</form>
</section>
<section>
<h2>Add shared directory</h2>
<form onsubmit="event.preventDefault(); fetch('/add-dir',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({dir:this.dir.value,community:this.community.value})}).then(()=>location.reload())">
<input name="dir" placeholder="/path/to/share" required style="width:300px">
<input name="community" placeholder="communauté (vide = toutes)" style="width:200px">
<button>Add dir</button>
</form>
</section>
<section>
<h2>Live chatroom</h2>
<form onsubmit="event.preventDefault(); fetch('/send',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({community:this.community.value,text:this.text.value})}).then(()=>location.reload())">
<input name="community" placeholder="community" required>
<input name="text" placeholder="live message" required style="width:300px">
<button>Send live</button>
</form>
<p><a href="/chat">Live chat JSON</a> · <a href="/wall">Wall JSON</a> · <a href="/files">Files</a> · <a href="/downloads">Downloads</a> · <a href="/search-results">Search results</a> · <a href="/config">Config</a></p>
</section>
<section>
<h2>Permanent wall (Slack/Discord style)</h2>
<form onsubmit="event.preventDefault(); fetch('/wall',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({community:this.community.value,text:this.text.value})}).then(()=>location.reload())">
<input name="community" placeholder="community" required>
<input name="text" placeholder="permanent message" required style="width:300px">
<button>Post to wall</button>
</form>
<div id="wall"></div>
<button onclick="loadOlderWall()">Charger les messages plus anciens</button>
<label><input type="checkbox" id="autoDel" onchange="fetch('/settings',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({bot_auto_delete:this.checked})})"> Autoriser le bot à supprimer les messages signalés (après réévaluation LLM)</label>
<script>
function wallAction(cid, ts, action) {
  fetch('/wall-' + action, {method:'POST', headers:{'Content-Type':'application/json'},
    body: JSON.stringify({community: cid, ts: ts})}).then(()=>location.reload());
}
</script>
</section>
<section>
<h2>Assistant permanent (bot)</h2>
<form onsubmit="event.preventDefault(); const f=this; fetch('/bot',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({community:f.community.value,message:f.message.value})}).then(r=>r.json()).then(d=>{document.getElementById('botreply').textContent=d.reply||d.error||''; f.message.value='';})">
<input name="community" placeholder="community (optional)">
<input name="message" placeholder="parle au bot..." required style="width:300px">
<button>Envoyer</button>
</form>
<pre id="botreply" style="white-space:pre-wrap;background:#f0f0f0;padding:.5rem;border-radius:4px;"></pre>
</section>
<form onsubmit="event.preventDefault(); fetch('/search',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({query:this.q.value})}).then(()=>setTimeout(()=>location.reload(),1500))">
<input name="q" placeholder="filename or part" style="width:300px">
<button>Search all peers</button>
</form>
<div id="results"></div>
</section>
<section>
<h2>Downloads</h2>
<div id="dls">Loading...</div>
</section>
<script>
function connect(cid, peer) {
  fetch('/connect', {method:'POST', headers:{'Content-Type':'application/json'},
    body: JSON.stringify({community: cid, peer: peer})})
    .then(r => r.text()).then(t => alert(t || 'ok'));
}
function invite(name, secret) {
  const link = 'f2f://' + encodeURIComponent(name) + '/' + encodeURIComponent(secret);
  const text = 'Invitation à la communauté « ' + name + ' »\n\nNom : ' + name + '\nSecret : ' + secret + '\n\nLien : ' + link;
  if (navigator.clipboard) {
    navigator.clipboard.writeText(text).then(() => alert('Invitation copiée !\n\nTu peux aussi télécharger un fichier :\n' + location.origin + '/invite-file?name=' + encodeURIComponent(name) + '&secret=' + encodeURIComponent(secret)));
  } else {
    prompt('Copie cette invitation :', text);
  }
}
function importInvite(file) {
  const reader = new FileReader();
  reader.onload = () => {
    fetch('/import-invite', {method:'POST', headers:{'Content-Type':'application/json'}, body: reader.result})
      .then(r => { if (!r.ok) return r.text().then(t => alert(t)); alert('Communauté importée'); location.reload(); });
  };
  reader.readAsText(file);
}
function mute(peer) {
  fetch('/mute', {method:'POST', headers:{'Content-Type':'application/json'}, body: JSON.stringify({peer})}).then(()=>alert('Pair masqué'));
}
  if (!confirm(action + ' ' + target.slice(0,8) + ' ?')) return;
  fetch('/mod', {method:'POST', headers:{'Content-Type':'application/json'},
    body: JSON.stringify({community: cid, target: target, action: action})})
    .then(r => { if (!r.ok) return r.text().then(t => alert('Erreur: ' + t)); alert(action + ' ok'); location.reload(); });
}
function loadOlderWall() {
  const cid = prompt('Community ID (or leave empty for first)');
  fetch('/wall-older?community=' + encodeURIComponent(cid||'')).then(()=>location.reload());
}
  // mode warning
  fetch('/status').then(r=>r.json()).then(s => {
    const el = document.getElementById('mode');
    if (s.relay) {
      el.innerHTML = '<strong style="color:#c00">⚠ Mode fallback (relay serveur)</strong><br>Le partage de fichiers est désactivé. Chat et mur restent disponibles.';
    } else {
      el.textContent = 'Direct P2P';
    }
  }).catch(()=>{});
  fetch('/search-results').then(r=>r.json()).then(hits => {
    let html = '<ul>';
    (hits||[]).forEach(h => {
      html += '<li>' + h.name + ' (' + h.size + ' bytes) from <span class="peer">' + h.peer_id.slice(0,8) + '</span> ' +
        '<button onclick="dl(\\'' + h.peer_id + '\\',\\'' + h.name + '\\',' + h.size + ')">Download</button></li>';
    });
    html += '</ul>';
    document.getElementById('results').innerHTML = html || '<p>No results yet</p>';
  });
  fetch('/downloads').then(r=>r.json()).then(dls => {
    let html = '<ul>';
    (dls||[]).forEach(d => {
      let pct = d.total ? Math.round(100*d.offset/d.total) : '?';
      html += '<li>' + d.name + ' — ' + pct + '% (' + d.offset + '/' + (d.total||'?') + ') ' + (d.speed||0) + ' B/s [' + d.status + '] from ' + d.peer_id.slice(0,8) + '</li>';
    });
    html += '</ul>';
    document.getElementById('dls').innerHTML = html || '<p>No downloads</p>';
  });
}
function dl(peer, name, size) {
  fetch('/download', {method:'POST', headers:{'Content-Type':'application/json'},
    body: JSON.stringify({peer, name, size})}).then(()=>refresh());
}
setInterval(refresh, 3000);
refresh();
</script>
</body></html>`)
	case "/config":
		c.mu.RLock()
		defer c.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(c.config)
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
		name := r.FormValue("name")
		if name == "" {
			name = "custom"
		}
		// forward to server (server will extract + sanitize)
		data, _ := io.ReadAll(file)
		html, css, err := templates.ExtractTemplate(data)
		if err != nil {
			http.Error(w, "archive rejected: "+err.Error(), http.StatusBadRequest)
			return
		}
		payload := map[string]string{
			"name": name,
			"html": html,
			"css":  css,
		}
		jb, _ := json.Marshal(payload)
		resp, err := http.Post(c.config.ServerURL+"/v1/templates", "application/json", bytes.NewReader(jb))
		if err != nil {
			http.Error(w, "server unreachable", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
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
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Text == "" {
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
			c.postWall(cid, req.Text)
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
		c.reportWallMessage(req.Community, req.TS)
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if req.To != "" {
			if err := c.sendPM(req.To, req.Text); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		} else {
			// find community ID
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
			c.broadcastChat(cid, req.Text)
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
	case "/search":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Query string `json:"query"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		c.mu.Lock()
		c.searchResults["latest"] = nil
		c.mu.Unlock()

		// 1. Accelerator: local trigram results immediately
		local := c.searchLocal(req.Query)
		c.mu.Lock()
		for _, m := range local {
			c.searchResults["latest"] = append(c.searchResults["latest"], SearchHit{
				Name: m.Name, Size: m.Size, Hash: m.Hash, PeerID: c.identity.ID,
			})
		}
		c.mu.Unlock()

		// 2. Prioritize fast peers
		b, _ := files.Encode("SEARCH", files.SearchReq{Query: req.Query})
		c.mu.RLock()
		var fast, slow []string
		for id := range c.conns {
			if c.scoreOf(id) > 100_000 { // >100 KB/s
				fast = append(fast, id)
			} else {
				slow = append(slow, id)
			}
		}
		c.mu.RUnlock()

		// ask fast peers first
		c.mu.RLock()
		for _, id := range fast {
			if sec, ok := c.conns[id]; ok {
				sec.WriteMessage(b)
			}
		}
		c.mu.RUnlock()

		// if few results after a short delay, ask slow peers
		go func() {
			time.Sleep(800 * time.Millisecond)
			c.mu.RLock()
			n := len(c.searchResults["latest"])
			c.mu.RUnlock()
			if n < 5 {
				c.mu.RLock()
				for _, id := range slow {
					if sec, ok := c.conns[id]; ok {
						sec.WriteMessage(b)
					}
				}
				c.mu.RUnlock()
			}
		}()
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if len(req.Peers) > 1 {
			c.startMultiDownload(req.Name, req.Size, req.Peers)
		} else {
			peer := req.Peer
			if peer == "" && len(req.Peers) == 1 {
				peer = req.Peers[0]
			}
			c.mu.RLock()
			if c.relayMode[peer] {
				c.mu.RUnlock()
				http.Error(w, "file sharing disabled in relay mode", http.StatusForbidden)
				return
			}
			c.mu.RUnlock()
			c.startDownload(peer, req.Name, req.Size)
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
		c.addCommunity(req.Name, req.Secret)
		w.WriteHeader(http.StatusNoContent)
	case "/add-dir":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Dir       string `json:"dir"`
			Community string `json:"community"` // optional
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Dir == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		c.addSharedDir(req.Dir, req.Community)
		w.WriteHeader(http.StatusNoContent)
		w.WriteHeader(http.StatusNoContent)
	case "/bot":
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Community string `json:"community"`
			Message   string `json:"message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Message == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var cid string
		c.mu.RLock()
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
		if cid == "" {
			http.Error(w, "no community", http.StatusBadRequest)
			return
		}
		reply, err := client.AskBot(c.config.ServerURL, cid, req.Message, c.identity)
		if err != nil {
			// fallback local for some commands
			reply = c.localBot(req.Message)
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
		// GET ?name=...&secret=... → download .f2finvite
		name := r.URL.Query().Get("name")
		secret := r.URL.Query().Get("secret")
		if name == "" || secret == "" {
			http.Error(w, "missing", http.StatusBadRequest)
			return
		}
		inv := invite.New(name, secret, c.config.ServerURL)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.f2finvite"`)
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
			c.mu.Unlock()
			client.SendSignal(c.config.ServerURL, cid, req.Peer, "DIAL "+c.config.ListenAddr, c.identity)
			fmt.Fprintf(w, "direct failed (%v), switched to relay mode", err)
			return
		}
		c.mu.Lock()
		c.conns[req.Peer] = sec
		c.mu.Unlock()
		go c.resumePending()
		go c.messageLoop(sec, req.Peer, cid)
		fmt.Fprint(w, "connected")
	default:
		http.NotFound(w, r)
	}
}

func (c *Client) localBot(msg string) string {
	lower := strings.ToLower(strings.TrimSpace(msg))
	switch {
	case lower == "/files" || strings.Contains(lower, "fichier") || strings.Contains(lower, "cherche"):
		return "Pour chercher des fichiers, utilise la section « Search files » ou poste /search <terme> dans le live chat. Les résultats apparaîtront avec un bouton Download."
	case lower == "/wall" || strings.Contains(lower, "mur") || strings.Contains(lower, "résumé"):
		c.mu.RLock()
		var total int
		for _, msgs := range c.wall {
			total += len(msgs)
		}
		c.mu.RUnlock()
		return fmt.Sprintf("Le mur permanent contient actuellement %d message(s) au total (toutes communautés). Consulte la section Wall ou GET /wall.", total)
	case lower == "/help":
		return "Commandes : /help /peers /status /diag /files /wall. Le bot serveur répond aussi si Ollama est activé."
	default:
		return "Bot local (Ollama non joignable). Essaie /help."
	}
}

func (c *Client) signalLoop() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		c.mu.RLock()
		comms := append([]CommunityConfig(nil), c.config.Communities...)
		server := c.config.ServerURL
		c.mu.RUnlock()
		for _, comm := range comms {
			msgs, err := client.PollSignals(server, comm.ID, c.identity)
			if err != nil {
				continue
			}
			for _, m := range msgs {
				payload, _ := m["payload"].(string)
				if len(payload) > 5 && payload[:5] == "DIAL " {
					endpoint := payload[5:]
					log.Printf("received DIAL request to %s", endpoint)
					sec, err := client.DialPeer(endpoint, comm.Secret, c.identity, comm.ID)
					if err != nil {
						log.Printf("dial back failed: %v", err)
						continue
					}
					from, _ := m["from"].(string)
					c.mu.Lock()
					c.conns[from] = sec
					c.mu.Unlock()
					go c.resumePending()
					go c.messageLoop(sec, from, comm.ID)
				}
			}
		}
	}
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

	args := flag.Args()
	if len(args) >= 2 {
		c.addCommunity(args[0], args[1])
		log.Printf("joined community %s", args[0])
	}

	if err := c.startListener(); err != nil {
		log.Fatal(err)
	}

	go c.heartbeatLoop()
	go c.signalLoop()
	go c.watchSharedDirs()
	if !c.loadIndex() {
		c.reindex()
	} else {
		// still push once at startup
		c.pushIndexes()
	}
	c.loadWalls()

	mux := http.NewServeMux()
	mux.HandleFunc("/", c.handleUI)
	mux.HandleFunc("/config", c.handleUI)
	mux.HandleFunc("/chat", c.handleUI)
	mux.HandleFunc("/wall", c.handleUI)
	mux.HandleFunc("/wall-delete", c.handleUI)
	mux.HandleFunc("/wall-report", c.handleUI)
	mux.HandleFunc("/send", c.handleUI)
	mux.HandleFunc("/files", c.handleUI)
	mux.HandleFunc("/search", c.handleUI)
	mux.HandleFunc("/search-results", c.handleUI)
	mux.HandleFunc("/downloads", c.handleUI)
	mux.HandleFunc("/download", c.handleUI)
	mux.HandleFunc("/add-community", c.handleUI)
	mux.HandleFunc("/add-dir", c.handleUI)
	mux.HandleFunc("/connect", c.handleUI)
	mux.HandleFunc("/status", c.handleUI)
	mux.HandleFunc("/invite-file", c.handleUI)
	mux.HandleFunc("/import-invite", c.handleUI)
	mux.HandleFunc("/mute", c.handleUI)
	mux.HandleFunc("/settings", c.handleUI)
	mux.HandleFunc("/set-server", c.handleUI)
	mux.HandleFunc("/set-language", c.handleUI)
	mux.HandleFunc("/upload-template", c.handleUI)
	mux.HandleFunc("/set-template", c.handleUI)
	mux.HandleFunc("/backup-offer", c.handleUI)
	mux.HandleFunc("/backup-request", c.handleUI)
	mux.HandleFunc("/server-info", c.handleUI)
	mux.HandleFunc("/avatar", c.handleUI)
	mux.HandleFunc("/wall-older", c.handleUI)
	mux.HandleFunc("/bot", c.handleUI)
	mux.HandleFunc("/mod", c.handleUI)

	c.ensureUIToken()
	addr := "127.0.0.1:1337"
	log.Printf("UI on http://%s  (token: %s)", addr, c.config.UIToken)
	log.Printf("Add ?token=%s to the URL or header X-F2F-Token", c.config.UIToken)
	log.Printf("f2f client peer_id=%s", c.identity.ID)
	log.Printf("local UI on http://%s", addr)

	go func() {
		log.Fatal(http.ListenAndServe(addr, mux))
	}()

	if *daemon {
		runTray(c)
	} else {
		// foreground: just wait
		select {}
	}
}
