package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/update"
)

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
	// Server replacement and theme refreshes use the same serialization as the
	// UI server setter; a reload cannot overlap an in-flight theme/catalog read.
	c.serverConfigMu.Lock()
	defer c.serverConfigMu.Unlock()
	c.templateServerMu.Lock()
	defer c.templateServerMu.Unlock()
	// Until the index cache or a fresh walk proves completeness, no background
	// heartbeat may publish an empty or partially restored index.
	c.mu.Lock()
	c.indexIncomplete = true
	c.mu.Unlock()
	dir, err := dataDir()
	if err != nil {
		return err
	}
	adoptLegacy(dir)
	path := filepath.Join(dir, "f2f-config.json")
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			log.Printf("no configuration yet, it will be created in %s", path)
		}
		return err
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	// Configurations written by older versions may contain longer profile
	// text. Keep the local copy safe as well as every outgoing payload.
	cfg.Nickname, _ = protocol.SanitizeNickname(cfg.Nickname)
	cfg.Description, _ = protocol.SanitizeProfileDescription(cfg.Description)
	if err := validateVoiceICEServers(cfg.VoiceICEServers); err != nil {
		return err
	}
	if cfg.ServerURL != "" && !validServerURL(cfg.ServerURL) {
		log.Printf("server address refused")
		cfg.ServerURL = ""
	}
	var legacy struct {
		RecentPeers json.RawMessage `json:"recent_peers"`
	}
	_ = json.Unmarshal(b, &legacy)
	legacyRecentPeers := len(legacy.RecentPeers) != 0
	for i := range cfg.Communities {
		// The identifier is frozen at creation. Recomputing it from the current
		// secret would lose a community after the first secret rotation.
		if !protocol.ValidCommunityID(cfg.Communities[i].ID) {
			cfg.Communities[i].ID = protocol.CommunityID(cfg.Communities[i].Name, cfg.Communities[i].Secret)
		}
	}
	// Older configurations stored a display name in a share scope. Convert
	// only unambiguous names to canonical IDs; ambiguous names remain marked
	// invalid below instead of being allowed to select another community.
	for i := range cfg.SharedDirs {
		if cfg.SharedDirs[i].Community == "" {
			continue
		}
		if id, ok := canonicalCommunityScope(cfg.Communities, cfg.SharedDirs[i].Community); ok && id != "" {
			cfg.SharedDirs[i].Community = id
		}
	}
	cfg.GitRemote = gitRemoteOrDefault(cfg.GitRemote)
	if !cfg.GitAutoCheck {
		cfg.GitAutoInstall = false
	}
	cfg.UpdateChannel = update.ChannelOrDefault(cfg.UpdateChannel)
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
			log.Printf("peer key unreadable, a new identity will be saved")
		} else if id, idErr := identityFromPrivate(raw); idErr != nil {
			log.Printf("peer key refused: %v", idErr)
		} else {
			restored = id
		}
	}
	// Revalidate old share roots without destroying the user's configuration.
	// A root that needs a new confirmation or resolves through a link is kept
	// out of indexing until it is added again through the normal share flow.
	invalidShares := make(map[string]bool)
	sharePaths := make(map[string]int, len(cfg.SharedDirs))
	for _, sd := range cfg.SharedDirs {
		sharePaths[filepath.Clean(sd.Path)]++
	}
	for _, sd := range cfg.SharedDirs {
		clean, shareErr := classifyShare(sd.Path)
		if shareErr != nil || clean != filepath.Clean(sd.Path) {
			invalidShares[sd.Path] = true
		}
		if sd.Community != "" {
			if _, ok := canonicalCommunityScope(cfg.Communities, sd.Community); !ok {
				invalidShares[sd.Path] = true
			}
		}
		if sharePaths[filepath.Clean(sd.Path)] > 1 {
			// Keep a hand-edited duplicate configuration out of indexing rather
			// than letting every pass fail on duplicate wire-format names.
			invalidShares[sd.Path] = true
		}
	}
	c.mu.Lock()
	beforeShares := append([]SharedDir(nil), c.config.SharedDirs...)
	serverChanged := c.config.ServerURL != cfg.ServerURL
	communitiesChanged := !sameCommunityConfigSnapshot(c.config.Communities, cfg.Communities)
	c.config = cfg
	c.configGeneration++
	knownChanged := c.pruneKnownPeersLocked()
	if serverChanged {
		c.resetThemeForServerLocked()
	}
	if serverChanged || communitiesChanged {
		c.invalidateServerStateLocked()
		for communityID := range c.peerListOK {
			c.peerListOK[communityID] = false
		}
	}
	c.invalidShares = invalidShares
	c.purgeIndexForShareChangeLocked(beforeShares)
	if restored != nil {
		c.identity = restored
	}
	c.mu.Unlock()
	if knownChanged {
		if err := c.saveKnownPeers(); err != nil {
			log.Printf("save known peers: %v", err)
		}
	}
	c.indexPaused.Store(cfg.IndexPaused)
	// Rewriting also removes the legacy plaintext recent_peers field; the
	// encrypted known-peers file is the only endpoint-hint cache going forward.
	if restored == nil || legacyRecentPeers {
		if err := c.saveConfig(); err != nil {
			log.Printf("save config: %v", err)
		}
	}
	log.Printf("configuration %s: %d communities, %d shares", path, len(cfg.Communities), len(cfg.SharedDirs))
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
	auto := "off"
	if cfg.GitAutoCheck {
		auto = "on"
	}
	install := "off"
	if cfg.GitAutoInstall {
		install = "on"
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
	description := "none"
	if cfg.Description != "" {
		description = "set"
	}
	log.Printf("[config] description %s", description)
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
	log.Printf("[config] rate limit global %s", formatRate(cfg.RateLimitGlobal))
	log.Printf("[config] rate limit per peer %s", formatRate(cfg.RateLimitPerPeer))
	log.Printf("[config] upload rate %s", formatRate(uploadBytesPerSecond(cfg)))
	log.Printf("[config] index poll %ds", poll)
	log.Printf("[config] index %s", index)
	log.Printf("[config] updates auto %s install %s", auto, install)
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
	return protocol.IdentityFromPrivate(raw)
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
		log.Printf("read %s: %v", src, err)
		return
	}
	dest := filepath.Join(dir, "f2f-config.json")
	if err := os.WriteFile(dest, b, 0600); err != nil {
		log.Printf("configuration recovery: %v", err)
		return
	}
	log.Printf("configuration recovered from %s", src)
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
		log.Printf("copy of %s: %v", src, err)
	}
}

// copyWalls copies JSON wall files into dest when dest does not exist yet.
func copyWalls(src, dest string) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return
	}
	if err := os.MkdirAll(dest, 0700); err != nil {
		log.Printf("walls %s: %v", dest, err)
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

// ensureUIToken creates the local UI secret on first run and stores it.
// saveConfig must not be called while c.mu is held: it locks the same mutex.
// A failure to create the secret is returned so startup can fail closed instead
// of leaving the local interface without an access token.
func (c *Client) ensureUIToken() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.config.UIToken != "" {
		return nil
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Errorf("ui token: %w", err)
	}
	c.config.UIToken = fmt.Sprintf("%x", b)
	if err := c.writeConfig(); err != nil {
		log.Printf("save config: %v", err)
	}
	return nil
}

// validServerURL accepts an http or https address with a host and no userinfo.
// localhost and private addresses stay allowed, including httptest URLs.
func validServerURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// checkUIAuth allows the request when it presents the local UI token
// via header, query string, or the cookie set by the first visit.
func (c *Client) checkUIAuth(w http.ResponseWriter, r *http.Request) bool {
	c.mu.RLock()
	token := c.config.UIToken
	c.mu.RUnlock()
	if token == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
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

// localBot answers when the server cannot.
// lang selects the same /help text as the server. The other replies stay in French.

// handleNickname stores the local display name and announces it.
func (c *Client) handleNickname(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var nickReq struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, 1024, &nickReq); err != nil {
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
}
