package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"f2f/internal/client"
	"f2f/internal/i18n"
	"f2f/internal/imageutil"
	"f2f/internal/protocol"
	"f2f/internal/update"
)

// probeServer records whether the configured server answers /v1/info.
// The wait is serverHTTPTimeout, so a slow public reply still counts as up.
func (c *Client) probeServer() {
	c.serverConfigMu.Lock()
	defer c.serverConfigMu.Unlock()
	c.mu.RLock()
	raw := strings.TrimRight(c.config.ServerURL, "/")
	themeGeneration := c.themeGeneration
	configGeneration := c.configGeneration
	c.mu.RUnlock()

	ok := false
	detail := ""
	probeStatus := "request failed"
	httpStatus := 0
	review := false
	var latency time.Duration
	var themeRev, termsHash string
	var probeExtras bool
	started := time.Now()
	infoResult, err := c.getServerInfo(raw, configGeneration, themeGeneration)
	if err != nil {
		detail = err.Error()
		latency = time.Since(started)
	} else {
		probeStatus = infoResult.status
		ok = infoResult.statusCode >= 200 && infoResult.statusCode < 300
		if !ok {
			httpStatus = infoResult.statusCode
		}
		if ok {
			var info struct {
				ReviewReported    bool            `json:"review_reported"`
				Ollama            bool            `json:"ollama"`
				OllamaUp          bool            `json:"ollama_up"`
				BotPeer           string          `json:"bot_peer"`
				OllamaExpert      bool            `json:"ollama_expert"`
				VoiceTranscribe   bool            `json:"voice_transcribe"`
				TermsSHA256       string          `json:"terms_sha256"`
				FilterWords       *bool           `json:"filter_words"`
				ClientPorts       [][]int         `json:"client_ports"`
				ThemesRev         string          `json:"themes_rev"`
				PeerEventsHold    bool            `json:"peer_events_hold"`
				CommunityItems    *bool           `json:"community_items"`
				Hooks             *bool           `json:"hooks"`
				Files             *bool           `json:"files"`
				ClientUpdates     json.RawMessage `json:"client_updates"`
				VoiceRoomMetadata string          `json:"voice_room_metadata"`
				Version           string          `json:"version"`
				Compat            *int            `json:"compat"`
				serverSizeInfo
			}
			decodeErr := json.Unmarshal(infoResult.body, &info)
			review = info.ReviewReported
			// A missing key is an older server: filtering stays on.
			// A present false is the admin switch. A failed probe leaves the previous value.
			words := true
			if info.FilterWords != nil {
				words = *info.FilterWords
			}
			c.mu.Lock()
			c.ollamaOn = info.Ollama
			c.ollamaUp = info.OllamaUp
			c.botPeer = ""
			if protocol.ValidPeerIDHash(info.BotPeer) {
				c.botPeer = info.BotPeer
			}
			c.ollamaExpert = info.OllamaExpert
			c.voiceTranscribe = info.VoiceTranscribe
			c.filterWords = words
			if info.CommunityItems != nil {
				c.communityItemsDisabled = !*info.CommunityItems
			}
			// A missing key is an older server: forge hooks stay available.
			if info.Hooks != nil {
				c.hooksDisabled = !*info.Hooks
			}
			// A missing key is an older server: file search and sharing stay available.
			if info.Files != nil {
				c.filesDisabled = !*info.Files
			}
			c.mu.Unlock()
			// A body that did not decode leaves the previous port ranges in place.
			if decodeErr == nil {
				c.noteClientPorts(info.ClientPorts)
				c.notePeerEventsHold(info.PeerEventsHold)
				c.noteUpdatePolicy(raw, info.ClientUpdates)
				c.setVoiceMetadata(info.VoiceRoomMetadata)
				c.noteServerLimits(info.serverSizeInfo)
				c.noteServerClaim(info.Version, info.Compat)
				themeRev = info.ThemesRev
			}
			latency = time.Since(started)
			termsHash = info.TermsSHA256
			probeExtras = true
		} else {
			detail = infoResult.status
			latency = time.Since(started)
		}
	}

	c.mu.Lock()
	wasChecked := !c.serverChecked.IsZero()
	wasOK := c.serverOK
	wasServer := c.serverLink
	c.serverOK = ok
	c.serverHTTPStatus = httpStatus
	c.serverDetail = detail
	now := time.Now()
	c.serverChecked = now
	c.serverLatency = latency
	c.reviewReported = review
	c.serverLink = raw
	if !ok {
		// A short silence does not drop the last server list and does not
		// open the peer directory. Open sessions stay up either way.
		if c.serverSeenAt.IsZero() && c.serverOutageSince.IsZero() {
			c.serverOutageSince = now
		}
		c.expireServerAdmissionLocked(now)
		c.clearServerReturnLocked()
	} else {
		c.serverSeenAt = now
		c.serverOutageSince = time.Time{}
		c.serverSight = make(map[string]map[string]time.Time)
		if wasChecked && !wasOK {
			c.noteServerReturnLocked(now)
		}
	}
	c.mu.Unlock()
	debugHTTPf("GET /v1/info %s status=%q duration=%s detail=%q", linkServer(raw), probeStatus, latency.Round(time.Millisecond), detail)
	if httpStatus != 0 {
		log.Printf("server HTTP %d: GET /v1/info status=%s (%s): %s", httpStatus, probeStatus, latency.Round(time.Millisecond), detail)
	} else if ev := linkEvent(wasChecked, wasOK, ok, wasServer, raw); ev != "" {
		if detail == "" {
			log.Printf("%s: GET /v1/info status=%s (%s)", ev, probeStatus, latency.Round(time.Millisecond))
		} else {
			log.Printf("%s: GET /v1/info status=%s (%s): %s", ev, probeStatus, latency.Round(time.Millisecond), detail)
		}
	}
	if ok && wasChecked && !wasOK {
		go c.resumeServerWork()
	}
	// Theme and terms are extra server reads. They wait until this peer may
	// contact the server again, so a return does not fetch them all at once.
	if probeExtras && c.serverWorkAllowed() {
		if themeRev != "" {
			c.noteThemeRevForConfig(themeRev, raw, themeGeneration)
		}
		c.noteTerms(raw, termsHash)
	}
	if !ok {
		c.mu.Lock()
		if c.updatePolicyOK {
			c.updatePolicyStale = true
		}
		c.mu.Unlock()
	}
}

// noteServerHTTPStatus records an HTTP error without declaring the server unreachable.
// A zero status clears the HTTP-specific banner state.
func (c *Client) noteServerHTTPStatus(status int) {
	c.mu.Lock()
	c.serverHTTPStatus = status
	c.mu.Unlock()
}

// linkEvent is the only heartbeat line: connected or disconnected, and only
// when the server link or the probed address changes. An empty string means
// the logs stay quiet. The address is the one this probe used, so a switch
// between localhost and a public host still names the server.
func linkEvent(wasChecked, wasOK, ok bool, wasServer, server string) string {
	if wasChecked && wasOK == ok && wasServer == server {
		return ""
	}
	server = linkServer(server)
	if ok {
		return "connected to " + server
	}
	return "disconnected from " + server
}

// linkServer is the server address written in a link log. Userinfo, a query,
// and a fragment are dropped so a pasted password is not copied into the file.
// A blank or broken value becomes "unknown server".
func linkServer(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" || strings.ContainsAny(raw, "\r\n") {
		return "unknown server"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "unknown server"
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	out := strings.TrimRight(u.String(), "/")
	if out == "" {
		return "unknown server"
	}
	return out
}

// refreshModerator records, for each joined community, whether this client is the creator.
// Only a creator is told when the server's index memory is running low. The
// detailed value comes from a separately signed info request, never from the
// public startup probe.
func (c *Client) refreshModerator() {
	if !c.serverWorkAllowed() {
		return
	}
	c.mu.RLock()
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	server := c.config.ServerURL
	generation := c.configGeneration
	c.mu.RUnlock()
	mod := false
	creators := map[string]bool{}
	memoryLevel := ""
	memoryPct := 0
	memoryFound := false
	var exposure []client.ExposureItem
	exposurePort := 0
	for _, comm := range comms {
		if comm.ID == "" {
			continue
		}
		role, err := client.GetRole(server, comm.ID, c.identity, comm.Secret)
		if err == nil && role == "creator" {
			creators[comm.ID] = true
			mod = true
			if !memoryFound {
				info, memoryErr := client.GetCreatorInfo(server, comm.ID, c.identity, comm.Secret)
				if memoryErr == nil {
					memoryLevel, memoryPct = info.Level, info.Percent
					exposure = append([]client.ExposureItem(nil), info.Exposure...)
					exposurePort = info.ExposurePort
					memoryFound = true
				}
			}
		}
	}
	c.mu.Lock()
	if !c.communitySnapshotCurrentLocked(comms, server, generation) {
		// The role and memory responses belong to an older configuration. Do
		// not replace role state after a leave/rejoin or install a partial map.
		c.mu.Unlock()
		return
	}
	c.moderator = mod
	c.creatorOf = creators
	c.indexMemory = memoryLevel
	c.indexMemoryPct = memoryPct
	c.exposure = exposure
	c.exposurePort = exposurePort
	c.mu.Unlock()
}

// renderHome writes the tabbed local interface.
func (c *Client) renderHome(w http.ResponseWriter) {
	c.mu.RLock()
	lang := c.config.Language
	server := c.config.ServerURL
	tplID := c.config.TemplateID
	c.mu.RUnlock()
	if lang == "" {
		lang = "fr_FR"
	}
	texts, err := json.Marshal(i18n.Dict(lang))
	if err != nil {
		http.Error(w, "ui", http.StatusInternalServerError)
		return
	}
	page := strings.ReplaceAll(homePage, "__TEXTS__", string(texts))
	avatarRefresh := "false"
	if debugLogging {
		avatarRefresh = "true"
	}
	page = strings.ReplaceAll(page, "__AVATAR_CACHE_REFRESH__", avatarRefresh)
	css := c.templateCSS(server, tplID)
	c.noteTemplateStamp(tplID, css)
	page = strings.ReplaceAll(page, "__EXTRA_CSS__", css)
	// The HTML embeds the UI from this process. Do not let a reload reuse an older page.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, page)
}

// sortStatePeers orders one community's participant rows by peer identifier.
// The nickname is ignored because a member can change it, and a refresh must
// not move the row. The caller paints connected and known peers from this list.
func sortStatePeers(peers []map[string]any) {
	sort.Slice(peers, func(i, j int) bool {
		left, _ := peers[i]["peer_id"].(string)
		right, _ := peers[j]["peer_id"].(string)
		return left < right
	})
}

// downloadBytesReceived returns the bytes already stored for one row.
// A ranged row counts only its own slice, not the absolute file offset.
func downloadBytesReceived(dl *Download) int64 {
	if dl == nil || dl.Offset < 0 {
		return 0
	}
	start := int64(0)
	if dl.End > 0 {
		start = dl.Start
	}
	got := dl.Offset - start
	if got < 0 {
		return 0
	}
	limit := dl.Total - start
	if dl.End > 0 {
		limit = dl.End - start
	}
	if limit >= 0 && got > limit {
		return limit
	}
	return got
}

// mergeDownloadStatus picks one status for a multi-source file.
// A source that already finished its range stays paused locally; that wait
// does not make the whole file look paused while another source is still moving.
func mergeDownloadStatus(rows []*Download) string {
	allDone := true
	active, queued, interrupted, errored, paused := false, false, false, false, false
	for _, dl := range rows {
		if dl == nil {
			continue
		}
		if dl.Status != "done" {
			allDone = false
		}
		switch dl.Status {
		case "active":
			active = true
		case "queued":
			queued = true
		case "interrupted":
			interrupted = true
		case "error":
			errored = true
		case "paused":
			if !dl.RangeDone {
				paused = true
			}
		}
	}
	switch {
	case allDone:
		return "done"
	case active:
		return "active"
	case queued:
		return "queued"
	case interrupted:
		return "interrupted"
	case errored:
		return "error"
	case paused:
		return "paused"
	default:
		return "active"
	}
}

// mergeDownloadGroup turns the per-source rows of one file into the single
// row shown in the transfer list. Progress is the bytes already received,
// and the speed is the sum of the sources still moving.
func mergeDownloadGroup(rows []*Download) *Download {
	if len(rows) == 0 {
		return nil
	}
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].PeerID < rows[j].PeerID
	})
	merged := *rows[0]
	merged.Sources = len(rows)
	merged.Offset = 0
	merged.Speed = 0
	merged.Start = 0
	merged.End = 0
	for _, dl := range rows {
		if dl == nil {
			continue
		}
		merged.Offset += downloadBytesReceived(dl)
		merged.Speed += dl.Speed
		if dl.Started > 0 && (merged.Started == 0 || dl.Started < merged.Started) {
			merged.Started = dl.Started
		}
		if dl.Status == "done" && dl.Path != "" {
			merged.Path = dl.Path
		}
	}
	if merged.Total > 0 && merged.Offset > merged.Total {
		merged.Offset = merged.Total
	}
	merged.Status = mergeDownloadStatus(rows)
	return &merged
}

// downloadsForUI copies download rows for the interface and folds each
// multi-source group into one row. The stored rows stay separate: each
// source still owns its own range.
func downloadsForUI(items map[string]*Download, now time.Time) []*Download {
	groups := make(map[string][]*Download)
	out := make([]*Download, 0, len(items))
	for _, d := range items {
		row := transferForUI(d, now)
		if row == nil {
			continue
		}
		if row.Group == "" {
			out = append(out, row)
			continue
		}
		groups[row.Group] = append(groups[row.Group], row)
	}
	for _, rows := range groups {
		if merged := mergeDownloadGroup(rows); merged != nil {
			out = append(out, merged)
		}
	}
	sortTransfersForUI(out)
	return out
}

// sortTransfersForUI orders download or upload rows by start time, then file
// name, then peer identifier. Progress and status stay out of the key so a
// refresh does not move a row that is still transferring.
func sortTransfersForUI(rows []*Download) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i] == nil || rows[j] == nil {
			return rows[j] == nil && rows[i] != nil
		}
		if rows[i].Started != rows[j].Started {
			return rows[i].Started < rows[j].Started
		}
		if rows[i].Name != rows[j].Name {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].PeerID < rows[j].PeerID
	})
}

// handleState returns the snapshot painted by the interface.
func (c *Client) handleState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	c.mu.RLock()
	defer c.mu.RUnlock()

	comms := make([]map[string]any, 0, len(c.config.Communities))
	for _, comm := range c.config.Communities {
		comms = append(comms, map[string]any{
			"name":    comm.Name,
			"id":      comm.ID,
			"creator": c.creatorOf[comm.ID],
		})
	}
	dirs := append([]SharedDir(nil), c.config.SharedDirs...)
	if dirs == nil {
		dirs = []SharedDir{}
	}

	peers := map[string][]map[string]any{}
	for cid, list := range c.peers {
		out := make([]map[string]any, 0, len(list))
		for _, p := range list {
			if p.PeerID == c.identity.ID {
				continue
			}
			sec := c.conns[p.PeerID]
			direct := sec != nil && c.linkCommunity[p.PeerID] == cid && !c.relayModeFor(p.PeerID, cid)
			out = append(out, map[string]any{
				"peer_id":         p.PeerID,
				"endpoint":        p.Endpoint,
				"public_endpoint": p.PublicEndpoint,
				"public_ip":       p.PublicIP,
				"last_seen":       p.LastSeen,
				"connected":       direct,
				"relay":           c.relayModeFor(p.PeerID, cid) && !direct,
				"name":            p.Name,
				"hostile":         p.NameHostile,
				"version":         p.Version,
				"dirty":           versionDirty(p.Version),
				"incompatible":    c.peerIncompatibleLocked(p.PeerID, cid),
			})
		}
		sortStatePeers(out)
		peers[cid] = out
	}

	now := time.Now()
	downs := downloadsForUI(c.downloads, now)
	ups := make([]*Download, 0, len(c.uploads))
	for _, d := range c.uploads {
		ups = append(ups, transferForUI(d, now))
	}
	sortTransfersForUI(ups)
	search := searchHitsForUI(c.searchResults["latest"])
	chat := c.chat
	if chat == nil {
		chat = map[string][]ChatMsg{}
	}
	pm := c.pm
	if pm == nil {
		pm = map[string][]ChatMsg{}
	}
	wall := c.wall
	if wall == nil {
		wall = map[string][]ChatMsg{}
	}

	// Keep the existing template reload path useful after a client restart:
	// older pages already reload when this stamp changes.
	stamp := c.templateStamp
	if c.uiInstanceID != "" {
		if stamp == "" {
			stamp = c.uiInstanceID
		} else {
			stamp += ":" + c.uiInstanceID
		}
	}
	w.Header().Set("Content-Type", "application/json")
	state := map[string]any{
		"server_url":              c.config.ServerURL,
		"server_ok":               c.serverOK,
		"server_http_status":      c.serverHTTPStatus,
		"server_detail":           c.serverDetail,
		"server_checked":          !c.serverChecked.IsZero(),
		"server_incompatible":     c.serverOK && c.serverCompatBad,
		"server_version":          c.serverVer,
		"indexing":                c.indexJobs > 0,
		"indexing_since":          c.indexStarted.Unix(),
		"indexing_files":          c.indexHashed.Load(),
		"index_paused":            c.indexPaused.Load(),
		"index_full_pending":      c.indexFullPending.Load(),
		"nickname":                c.config.Nickname,
		"description":             c.config.Description,
		"avatar":                  safeAvatarData(c.config.Avatar),
		"avatar_pick":             safeAvatarPick(c.config.AvatarPick),
		"profiles":                c.profilesForUI(),
		"profile_rev":             c.profileRev,
		"bot_avatar":              defaultAvatar(),
		"bot_peer":                c.botPeer,
		"moderator":               c.moderator,
		"theme_moderator":         c.themeModerator,
		"ollama":                  c.ollamaOn,
		"ollama_up":               c.ollamaUp,
		"ollama_expert":           c.ollamaExpert,
		"index_memory":            c.indexMemory,
		"index_memory_percent":    c.indexMemoryPct,
		"exposure":                append([]client.ExposureItem(nil), c.exposure...),
		"exposure_port":           c.exposurePort,
		"hooks_allowed":           !c.hooksDisabled,
		"files_allowed":           !c.filesDisabled,
		"listen":                  c.config.ListenAddr,
		"self":                    c.identity.ID,
		"language":                c.config.Language,
		"template_id":             c.config.TemplateID,
		"template_stamp":          stamp,
		"ui_instance":             c.uiInstanceID,
		"download_dir":            c.config.DownloadDir,
		"share_downloads":         c.config.ShareDownloads,
		"persist_chat_outbox":     c.config.PersistChatOutbox,
		"git_check":               c.gitCheckNote,
		"max_downloads":           transferSlots(c.config.MaxDownloads, defaultMaxDownloads),
		"max_uploads":             transferSlots(c.config.MaxUploads, defaultMaxUploads),
		"upload_mbps":             c.config.UploadMBps,
		"communities":             comms,
		"hooks":                   c.hookState(),
		"mod_policies":            c.modPolicyState(),
		"wall_mod_only":           c.wallModOnlyState(),
		"wall_banned":             c.wallBannedState(),
		"wall_banned_peers":       c.wallBannedPeersState(),
		"word_filter":             c.wordFilterState(),
		"shared_dirs":             dirs,
		"peers":                   peers,
		"chat":                    chat,
		"pm":                      pm,
		"wall":                    wall,
		"community_items":         c.communityItemState(),
		"community_items_enabled": !c.communityItemsDisabled,
		"community_item_sync":     c.communityItemLinkState(),
		"wall_loading":            c.wallLoading,
		"wall_sync":               c.wallLinkState(),
		"wall_older":              c.wallOlderState(),
		"downloads":               downs,
		"uploads":                 ups,
		"search":                  search,
		"search_status":           c.searchStatus,
		"terms_text":              c.termsText,
		"terms_pending":           c.termsPending(),
		"reports":                 c.reportState(),
	}
	for key, value := range c.updateUIStateLocked() {
		state[key] = value
	}
	json.NewEncoder(w).Encode(state)
}

type browseEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// handleRemoveDir stops sharing one directory chosen in the interface.
func (c *Client) handleRemoveDir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Dir       string `json:"dir"`
		Community string `json:"community"`
	}
	if err := decodeJSON(r, 8192, &req); err != nil || req.Dir == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c.removeSharedDir(req.Dir, req.Community)
	w.WriteHeader(http.StatusNoContent)
}

// handleBrowse lists child folders so a share can be chosen without typing a path.
func (c *Client) handleBrowse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			http.Error(w, "dossier personnel introuvable", http.StatusInternalServerError)
			return
		}
		path = home
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		http.Error(w, "dossier inaccessible", http.StatusBadRequest)
		return
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		http.Error(w, "lecture impossible", http.StatusForbidden)
		return
	}
	dirs := make([]browseEntry, 0)
	for _, e := range entries {
		name := e.Name()
		// A symlink is not listed. IsDir is false for a link, even when the
		// target is a directory: the name in this folder is not the tree behind it.
		if !e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		dirs = append(dirs, browseEntry{Name: name, Path: filepath.Join(path, name)})
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
	parent := filepath.Dir(path)
	if parent == path {
		parent = ""
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"path":   path,
		"parent": parent,
		"dirs":   dirs,
	})
}

// handleSetServer stores the server address and checks it immediately.
func (c *Client) handleSetServer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if err := decodeJSON(r, 2048, &req); err != nil || strings.TrimSpace(req.URL) == "" {
		http.Error(w, "adresse manquante", http.StatusBadRequest)
		return
	}
	server := strings.TrimRight(strings.TrimSpace(req.URL), "/")
	if !validServerURL(server) {
		http.Error(w, "adresse serveur refusée", http.StatusBadRequest)
		return
	}
	c.serverConfigMu.Lock()
	defer c.serverConfigMu.Unlock()
	c.templateServerMu.Lock()
	defer c.templateServerMu.Unlock()
	c.mu.Lock()
	changed := c.config.ServerURL != server
	if changed {
		c.config.ServerURL = server
		c.configGeneration++
		c.resetThemeForServerLocked()
		c.invalidateServerStateLocked()
		c.updatePolicy = update.Policy{}
		c.updatePolicyOK = false
		c.updatePolicyStale = false
		c.updatePolicyServer = ""
	}
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if changed {
		_ = os.Remove(statePath(updatePolicyFile))
	}
	go c.probeServer()
	w.WriteHeader(http.StatusNoContent)
}

// handleSetLanguage stores the interface language.
func (c *Client) handleSetLanguage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Language string `json:"language"`
	}
	if err := decodeJSON(r, 1024, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if req.Language != "fr_FR" && req.Language != "en_US" {
		http.Error(w, "langue inconnue", http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	c.config.Language = req.Language
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSettings stores local transfer and pending-chat persistence settings.
// The upload cap is in mebibytes per second. 0 and -1 mean unlimited.
// Any other value below 1 MiB/s is refused before anything is saved.
func (c *Client) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PersistChatOutbox *bool    `json:"persist_chat_outbox"`
		MaxDownloads      *int     `json:"max_downloads"`
		MaxUploads        *int     `json:"max_uploads"`
		UploadMBps        *float64 `json:"upload_mbps"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var uploadMBps int
	if req.UploadMBps != nil {
		stored, ok := storedUploadMBps(*req.UploadMBps)
		if !ok {
			http.Error(w, "débit montant invalide", http.StatusBadRequest)
			return
		}
		uploadMBps = stored
	}
	c.mu.Lock()
	if req.PersistChatOutbox != nil {
		c.config.PersistChatOutbox = *req.PersistChatOutbox
	}
	if req.MaxDownloads != nil {
		c.config.MaxDownloads = storedTransferSlots(*req.MaxDownloads)
	}
	if req.MaxUploads != nil {
		c.config.MaxUploads = storedTransferSlots(*req.MaxUploads)
	}
	if req.UploadMBps != nil {
		c.config.UploadMBps = uploadMBps
	}
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if req.PersistChatOutbox != nil {
		if err := c.persistChatOutbox(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if req.MaxDownloads != nil || req.MaxUploads != nil {
		c.promoteDownloads()
		c.promoteUploads()
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleServerInfo proxies the server's public info, used before creating a community.
func (c *Client) handleServerInfo(w http.ResponseWriter, r *http.Request) {
	c.serverConfigMu.Lock()
	defer c.serverConfigMu.Unlock()
	c.mu.RLock()
	server := strings.TrimRight(c.config.ServerURL, "/")
	configGeneration := c.configGeneration
	themeGeneration := c.themeGeneration
	c.mu.RUnlock()
	result, err := c.getServerInfo(server, configGeneration, themeGeneration)
	if err != nil {
		http.Error(w, "serveur injoignable", http.StatusBadGateway)
		return
	}
	if contentType := result.header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(result.statusCode)
	_, _ = w.Write(result.body)
}

// handlePrepareImage decodes an uploaded picture and returns a small data URL.
// A PNG stays a PNG and a JPEG stays a JPEG. The original file is not kept.
func (c *Client) handlePrepareImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, imageutil.MaxInput+1))
	if err != nil || len(data) > imageutil.MaxInput {
		http.Error(w, "image trop lourde", http.StatusBadRequest)
		return
	}
	format, pixels, err := imageutil.Reencode(data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	mime := "image/jpeg"
	if format == "png" {
		mime = "image/png"
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"data_url": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(pixels),
	})
}

// handleAvatar stores a small JPEG or PNG shown to connected members.
// The original file is reduced before it is kept, so a large photo is not sent as-is.
func (c *Client) handleAvatar(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Data string `json:"data"`
		Pick string `json:"pick"`
	}
	if err := decodeJSON(r, 12<<20, &req); err != nil {
		http.Error(w, "image trop lourde ou illisible", http.StatusBadRequest)
		return
	}
	if req.Pick != "" {
		if req.Data != "" {
			http.Error(w, "image refusée", http.StatusBadRequest)
			return
		}
		if err := c.pickAvatar(req.Pick); err != nil {
			if errors.Is(err, errAvatarPick) {
				http.Error(w, "avatar refusé", http.StatusBadRequest)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	next, err := shrinkAvatar(req.Data)
	if err != nil || next == "" {
		http.Error(w, "image refusée", http.StatusBadRequest)
		return
	}
	if err := c.storeAvatar(next, ""); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleMute hides or shows messages from a peer in the local client.
func (c *Client) handleMute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Community string `json:"community"`
		Peer      string `json:"peer"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil || req.Peer == "" || req.Community == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	if !c.creatorOf[req.Community] {
		c.mu.Unlock()
		http.Error(w, "not moderator", http.StatusForbidden)
		return
	}
	if c.muted == nil {
		c.muted = map[string]bool{}
	}
	c.muted[req.Peer] = !c.muted[req.Peer]
	on := c.muted[req.Peer]
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"muted": on})
}

// handleWallDelete removes one wall message and pushes the encrypted wall.
func (c *Client) handleWallDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Community string `json:"community"`
		TS        int64  `json:"ts"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil || req.Community == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	canDelete := c.creatorOf[req.Community]
	foundMessage := false
	if !canDelete {
		canDelete = true
		for _, msg := range c.wall[req.Community] {
			if msg.TS == req.TS {
				foundMessage = true
				if msg.From != c.identity.ID {
					canDelete = false
					break
				}
			}
		}
		canDelete = canDelete && foundMessage
	}
	c.mu.RUnlock()
	if !canDelete {
		http.Error(w, "not allowed to delete this wall message", http.StatusForbidden)
		return
	}
	if err := c.deleteWallMessage(req.Community, req.TS); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleWallIgnore dismisses the reports of one post and leaves the post.
// Only the moderator of that community may ask. A new report lists it again.
func (c *Client) handleWallIgnore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Community string `json:"community"`
		TS        int64  `json:"ts"`
	}
	if err := decodeJSON(r, 4096, &req); err != nil || req.Community == "" || req.TS == 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := c.ignoreWallReport(req.Community, req.TS); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleWallOlder asks the server for the wall and shows one older page
// in front of the messages already on screen.
func (c *Client) handleWallOlder(w http.ResponseWriter, r *http.Request) {
	cid := r.URL.Query().Get("community")
	c.mu.RLock()
	var secret string
	if comm, ok := c.communityByIDOrName(cid); ok {
		secret = comm.Secret
		cid = comm.ID
	}
	c.mu.RUnlock()
	if secret == "" {
		http.Error(w, "communauté inconnue", http.StatusBadRequest)
		return
	}
	c.mu.RLock()
	shown := len(c.wall[cid])
	c.mu.RUnlock()
	c.syncWall(cid, secret, shown)
	w.WriteHeader(http.StatusNoContent)
}

// handleUI serves the local interface after the UI token check.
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
	case "/voice":
		c.renderVoicePage(w, r)
	case "/voice/config":
		c.handleVoiceConfig(w, r)
	case "/voice/signals":
		c.handleVoiceSignals(w, r)
	case "/voice/room":
		c.handleVoiceRoom(w, r)
	case "/voice/transcribe":
		c.handleVoiceTranscribe(w, r)
	case "/voice/transcribe-load":
		c.handleVoiceTranscribeLoad(w, r)
	case "/voice/transcribe-release":
		c.handleVoiceTranscribeRelease(w, r)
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
		c.handleNickname(w, r)
	case "/description":
		c.handleDescription(w, r)
	case "/index-pause":
		c.handleIndexPause(w, r)
	case "/reindex":
		c.handleReindex(w, r)
	case "/server-info":
		c.handleServerInfo(w, r)
	case "/prepare-image":
		c.handlePrepareImage(w, r)
	case "/avatar":
		c.handleAvatar(w, r)
	case "/avatar-catalog":
		c.handleAvatarCatalog(w, r)
	case "/avatar-face":
		c.handleAvatarFace(w, r)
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
	case "/git-update":
		c.handleGitUpdate(w, r)
	case "/git-auto":
		c.handleGitAuto(w, r)
	case "/update-channel":
		c.handleUpdateChannel(w, r)
	case "/backup-offer":
		c.handleBackupOffer(w, r)
	case "/backup-request":
		c.handleBackupRequest(w, r)
	case "/upload-template":
		c.handleUploadTemplate(w, r)
	case "/chat":
		c.handleChatList(w, r)
	case "/wall":
		c.handleWallUI(w, r)
	case "/wall-report":
		c.handleWallReportUI(w, r)
	case "/community-items-create":
		c.handleCommunityItemsCreateUI(w, r)
	case "/community-items-action":
		c.handleCommunityItemsActionUI(w, r)
	case "/community-items-report":
		c.handleCommunityItemsReportUI(w, r)
	case "/community-items-vote":
		c.handleCommunityItemsVoteUI(w, r)
	case "/community-items-react":
		c.handleCommunityItemsReactUI(w, r)
	case "/community-items-ignore":
		c.handleCommunityItemsIgnoreUI(w, r)
	case "/community-items-archives":
		c.handleCommunityItemsArchivesUI(w, r)
	case "/community-items-refresh":
		c.handleCommunityItemsRefreshUI(w, r)
	case "/send":
		c.handleSend(w, r)
	case "/downloads":
		c.handleDownloads(w, r)
	case "/search-results":
		c.handleSearchResults(w, r)
	case "/manual":
		c.handleManual(w, r)
	case "/search":
		c.handleSearchUI(w, r)
	case "/open-location":
		c.handleOpenLocation(w, r)
	case "/open-download-folder":
		c.handleOpenDownloadFolder(w, r)
	case "/download":
		c.handleDownloadUI(w, r)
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
		c.handleLeaveUI(w, r)
	case "/transfer":
		c.handleTransferUI(w, r)
	case "/add-community":
		c.handleAddCommunityUI(w, r)
	case "/download-dir":
		c.handleDownloadDir(w, r)
	case "/add-dir":
		c.handleAddDirUI(w, r)
	case "/bot":
		c.handleBotUI(w, r)
	case "/mod":
		c.handleModUI(w, r)
	case "/invite-file":
		c.handleInviteFile(w, r)
	case "/import-invite":
		c.handleImportInvite(w, r)
	case "/connect":
		c.handleConnectUI(w, r)
	default:
		http.NotFound(w, r)
	}
}
