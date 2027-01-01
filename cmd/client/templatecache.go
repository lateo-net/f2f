package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	"f2f/internal/protocol"
	"f2f/internal/templates"
)

// cachedTemplateCap is how many uploaded themes this client keeps on disk.
// A later theme replaces the oldest copy that is not the one currently selected.
const cachedTemplateCap = 32

// cachedTemplate is one uploaded appearance kept so it can be chosen again
// when the server does not answer. The stylesheet was already checked by
// the server, and it is checked again before it is written or applied.
type cachedTemplate struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CSS       string `json:"css"`
	CreatedAt string `json:"created_at,omitempty"`
	Version   string `json:"version,omitempty"`
}

// cachedTemplateDir is the folder of themes this client has already retrieved.
func cachedTemplateDir() string {
	return statePath("templates")
}

// cachedTemplatePath returns the file of one uploaded theme.
// The id must be a stored theme id, so the name cannot leave that folder.
func cachedTemplatePath(id string) (string, bool) {
	if !templates.ValidTemplateID(id) {
		return "", false
	}
	return filepath.Join(cachedTemplateDir(), id+".json"), true
}

// escapeTemplateCSS keeps a stylesheet from closing the page style tag.
func escapeTemplateCSS(css string) string {
	return strings.ReplaceAll(css, "</", "<\\/")
}

// storeCachedTemplate writes one locally stored theme. Remote downloads use
// storeCachedTemplateVersion so their revision is not silently discarded.
func storeCachedTemplate(id, name, css, createdAt string) error {
	return storeCachedTemplateVersion(id, name, css, createdAt, "")
}

// storeCachedTemplateVersion writes one retrieved theme after the stylesheet is
// checked. The version is optional for compatibility with older cache files and
// older servers; a missing version makes the next catalog read fetch again.
func storeCachedTemplateVersion(id, name, css, createdAt, version string) error {
	path, ok := cachedTemplatePath(id)
	if !ok {
		return os.ErrInvalid
	}
	_, clean, err := templates.Sanitize("", css)
	if err != nil {
		return err
	}
	label := templates.CapitalizeName(name)
	if label == "" || len(label) > 200 {
		label = id
	}
	if err := os.MkdirAll(cachedTemplateDir(), 0700); err != nil {
		return err
	}
	body, err := json.Marshal(cachedTemplate{ID: id, Name: label, CSS: clean, CreatedAt: createdAt, Version: version})
	if err != nil {
		return err
	}
	if len(body) > templates.MaxTemplateSize+8192 {
		return os.ErrInvalid
	}
	trimCachedTemplates(id)
	return os.WriteFile(path, body, 0600)
}

// touchCachedTemplate marks a theme as recently used so a full folder
// drops an older unused copy first.
func touchCachedTemplate(id string) {
	path, ok := cachedTemplatePath(id)
	if !ok {
		return
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
}

// loadCachedTemplate reads one theme this client already retrieved.
// A missing, oversized, or refused stylesheet is treated as absent.
func loadCachedTemplate(id string) (cachedTemplate, bool) {
	path, ok := cachedTemplatePath(id)
	if !ok {
		return cachedTemplate{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return cachedTemplate{}, false
	}
	defer f.Close()
	var row cachedTemplate
	if json.NewDecoder(io.LimitReader(f, int64(templates.MaxTemplateSize)+8192)).Decode(&row) != nil {
		return cachedTemplate{}, false
	}
	if row.ID != id {
		return cachedTemplate{}, false
	}
	_, clean, err := templates.Sanitize("", row.CSS)
	if err != nil {
		return cachedTemplate{}, false
	}
	row.CSS = clean
	if templates.CapitalizeName(row.Name) == "" {
		row.Name = id
	} else {
		row.Name = templates.CapitalizeName(row.Name)
	}
	touchCachedTemplate(id)
	return row, true
}

// listCachedTemplates returns the uploaded themes kept on this client.
// Shipped appearances are added later by the appearance list.
func listCachedTemplates() []map[string]string {
	entries, err := os.ReadDir(cachedTemplateDir())
	if err != nil {
		return nil
	}
	var rows []cachedTemplate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		row, ok := loadCachedTemplate(id)
		if !ok {
			continue
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Name == rows[j].Name {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].Name < rows[j].Name
	})
	out := make([]map[string]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]string{
			"id": row.ID, "name": row.Name, "created_at": row.CreatedAt,
		})
	}
	return out
}

// dropCachedTemplate removes one theme this client had kept.
func dropCachedTemplate(id string) {
	path, ok := cachedTemplatePath(id)
	if !ok {
		return
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		log.Printf("template cache: %v", err)
	}
}

// pruneCachedTemplates deletes copies the server no longer lists.
// A theme removed after a report must not stay selectable from the local copy.
func pruneCachedTemplates(keep map[string]bool) {
	entries, err := os.ReadDir(cachedTemplateDir())
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if keep[id] {
			continue
		}
		dropCachedTemplate(id)
	}
}

// trimCachedTemplates drops the oldest copies when the folder is full.
// The theme about to be written, and the one currently selected, are kept.
func trimCachedTemplates(keepID string) {
	entries, err := os.ReadDir(cachedTemplateDir())
	if err != nil {
		return
	}
	type stamped struct {
		id  string
		mod time.Time
	}
	var rows []stamped
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if !templates.ValidTemplateID(id) || id == keepID {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		rows = append(rows, stamped{id: id, mod: info.ModTime()})
	}
	extra := len(rows) - cachedTemplateCap
	if _, err := os.Stat(filepath.Join(cachedTemplateDir(), keepID+".json")); err != nil {
		// The new file is not in the folder yet, so the cap leaves one free slot.
		extra = len(rows) + 1 - cachedTemplateCap
	}
	if extra <= 0 {
		return
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].mod.Before(rows[j].mod) })
	for i := 0; i < extra && i < len(rows); i++ {
		dropCachedTemplate(rows[i].id)
	}
}

// fetchRemoteTemplate downloads one appearance from the server.
// code is the HTTP status, or 0 when the server could not be asked.
func (c *Client) fetchRemoteTemplate(server, id string) (cachedTemplate, int, error) {
	server = strings.TrimRight(server, "/")
	if server == "" || id == "" {
		return cachedTemplate{}, 0, os.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), serverHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/v1/template?id="+url.QueryEscape(id), nil)
	if err != nil {
		return cachedTemplate{}, 0, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return cachedTemplate{}, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return cachedTemplate{}, resp.StatusCode, nil
	}
	var tpl struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		CSS       string `json:"css"`
		CreatedAt string `json:"created_at"`
		Version   string `json:"version"`
	}
	// The sheet is capped at the size the server stores, plus the JSON wrapper.
	if err := json.NewDecoder(io.LimitReader(resp.Body, int64(templates.MaxTemplateSize)+8192)).Decode(&tpl); err != nil {
		return cachedTemplate{}, resp.StatusCode, err
	}
	if tpl.ID == "" {
		tpl.ID = id
	}
	if tpl.ID != id {
		return cachedTemplate{}, resp.StatusCode, fmt.Errorf("template id mismatch: got %q, want %q", tpl.ID, id)
	}
	log.Printf("template %s downloaded", id)
	return cachedTemplate{ID: tpl.ID, Name: tpl.Name, CSS: tpl.CSS, CreatedAt: tpl.CreatedAt, Version: tpl.Version}, resp.StatusCode, nil
}

// templateCacheCurrent reports whether a cached stylesheet matches the catalog
// revision. A server version is authoritative because created_at has only
// one-second resolution. With an older server that has no version, the old
// date comparison remains a compatibility fallback; a cache without a version
// is never treated as current when the server supplies one.
func templateCacheCurrent(cached cachedTemplate, row map[string]string) bool {
	if remoteVersion := row["version"]; remoteVersion != "" {
		return cached.Version == remoteVersion
	}
	return cached.Version == "" && cached.CreatedAt != "" && cached.CreatedAt == row["created_at"]
}

// templateFetchMetadata keeps revision metadata returned with the stylesheet.
// A catalog version is deliberately not copied onto a GET response: the GET may
// have raced with a newer save. If an older server omits both fields, the
// catalog date is retained for compatibility, while the empty version forces a
// later catalog read to verify the copy again.
func templateFetchMetadata(tpl cachedTemplate, row map[string]string) (createdAt, version string) {
	createdAt = tpl.CreatedAt
	if createdAt == "" && tpl.Version == "" {
		createdAt = row["created_at"]
	}
	return createdAt, tpl.Version
}

// rememberListedTemplates keeps a local copy of each theme the server just listed.
// A copy already stored with the same revision is left as it is. The download
// stops when the list is long or the server is slow, so the appearance menu
// still opens.
func (c *Client) rememberListedTemplates(server string, rows []map[string]string) {
	keep := map[string]bool{}
	deadline := time.Now().Add(8 * time.Second)
	fetched := 0
	for _, row := range rows {
		id := row["id"]
		if _, builtin := templates.Lookup(id); builtin || !templates.ValidTemplateID(id) {
			continue
		}
		keep[id] = true
		if fetched >= cachedTemplateCap || time.Now().After(deadline) {
			continue
		}
		if cached, ok := loadCachedTemplate(id); ok && templateCacheCurrent(cached, row) {
			continue
		}
		tpl, code, err := c.fetchRemoteTemplate(server, id)
		fetched++
		if err != nil || code != http.StatusOK {
			continue
		}
		createdAt, version := templateFetchMetadata(tpl, row)
		if err := storeCachedTemplateVersion(id, firstNonEmpty(tpl.Name, row["name"]), tpl.CSS, createdAt, version); err != nil {
			log.Printf("template cache: %v", err)
		}
	}
	pruneCachedTemplates(keep)
}

// firstNonEmpty returns the first non-empty string.
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// templateStampOf names the appearance currently on screen.
// The stylesheet hash changes when the same theme id is saved again.
func templateStampOf(id, css string) string {
	if id == "" {
		id = "light"
	}
	sum := sha256.Sum256([]byte(css))
	return id + ":" + hex.EncodeToString(sum[:8])
}

// noteTemplateStamp records the appearance just written into the page.
func (c *Client) noteTemplateStamp(id, css string) {
	c.mu.RLock()
	server := strings.TrimRight(c.config.ServerURL, "/")
	generation := c.themeGeneration
	c.mu.RUnlock()
	_ = c.noteTemplateStampForConfig(id, css, server, generation)
}

// noteTemplateStampForConfig records a stamp only if the theme refresh still
// belongs to the same server generation.
func (c *Client) noteTemplateStampForConfig(id, css, server string, generation uint64) bool {
	stamp := templateStampOf(id, css)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.themeConfigCurrentLocked(server, generation) {
		return false
	}
	c.templateStamp = stamp
	return true
}

// noteTemplateListRequest logs the first theme-list request of this process.
// Later list reads, including the one after a theme revision changes, stay quiet.
func (c *Client) noteTemplateListRequest() {
	c.mu.Lock()
	first := !c.themeListAsked
	c.themeListAsked = true
	c.mu.Unlock()
	if first {
		log.Printf("template list requested")
	}
}

// fetchTemplateCatalog reads the theme list. ok is false when the server
// does not answer with a usable list. The stylesheet is not in this reply.
func (c *Client) fetchTemplateCatalog(server string) ([]map[string]string, bool) {
	server = strings.TrimRight(server, "/")
	if server == "" {
		return nil, false
	}
	c.noteTemplateListRequest()
	ctx, cancel := context.WithTimeout(context.Background(), serverHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server+"/v1/templates", nil)
	if err != nil {
		return nil, false
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var body struct {
		Templates []map[string]string `json:"templates"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body) != nil {
		return nil, false
	}
	return body.Templates, true
}

// refreshActiveTemplate looks for a newer save of the theme currently selected.
// Shipped appearances do not change on the server. A newer date downloads the
// stylesheet; the page reloads only when that stylesheet or the theme id changed.
// A theme the server no longer lists returns the page to light.
// The result is false when the server list could not be read, so the caller
// can try again when the revision is announced once more.
func (c *Client) refreshActiveTemplate() bool {
	c.mu.RLock()
	server := strings.TrimRight(c.config.ServerURL, "/")
	generation := c.themeGeneration
	c.mu.RUnlock()
	return c.refreshActiveTemplateForConfig(server, generation)
}

// refreshActiveTemplateForConfig binds a theme refresh to one server
// generation. templateServerMu keeps a server replacement from overlapping the
// catalog, cache, and publication steps; the generation checks also cover
// callers that change configuration directly.
func (c *Client) refreshActiveTemplateForConfig(server string, generation uint64) bool {
	if !c.templateCheckMu.TryLock() {
		return false
	}
	defer c.templateCheckMu.Unlock()
	c.templateServerMu.Lock()
	defer c.templateServerMu.Unlock()

	c.mu.RLock()
	if !c.themeConfigCurrentLocked(server, generation) {
		c.mu.RUnlock()
		return false
	}
	id := strings.TrimSpace(c.config.TemplateID)
	c.mu.RUnlock()
	if id == "" {
		id = "light"
	}
	if templates.IsBuiltin(id) || !templates.ValidTemplateID(id) {
		return true
	}
	remote, ok := c.fetchTemplateCatalog(server)
	if !ok {
		return false
	}
	shown, replace := templates.Collapse(remote)
	want := id
	if keep := replace[id]; keep != "" {
		want = keep
	}
	// An uploaded copy of a shipped name is retargeted to that appearance.
	// Collapse does not list builtins, so the catalog row is not required.
	if b, builtin := templates.Lookup(want); builtin {
		if want != id {
			dropCachedTemplate(id)
			c.askTemplateDrops(server, replace)
		}
		css := escapeTemplateCSS(b.CSS)
		return c.adoptActiveTemplateForConfig(want, css, templateStampOf(want, css), server, generation)
	}
	var row map[string]string
	for _, item := range shown {
		if item["id"] == want {
			row = item
			break
		}
	}
	if row == nil {
		return c.adoptActiveTemplateForConfig("light", "", "", server, generation)
	}
	cached, have := loadCachedTemplate(want)
	if want == id && have && templateCacheCurrent(cached, row) {
		return c.noteTemplateStampForConfig(id, escapeTemplateCSS(cached.CSS), server, generation)
	}
	tpl, code, err := c.fetchRemoteTemplate(server, want)
	if code == http.StatusNotFound {
		dropCachedTemplate(want)
		return c.adoptActiveTemplateForConfig("light", "", "", server, generation)
	}
	if err != nil || code != http.StatusOK {
		return false
	}
	_, clean, sanErr := templates.Sanitize("", tpl.CSS)
	if sanErr != nil {
		return false
	}
	css := escapeTemplateCSS(clean)
	same := want == id && have && escapeTemplateCSS(cached.CSS) == css
	createdAt, version := templateFetchMetadata(tpl, row)
	if err := storeCachedTemplateVersion(want, firstNonEmpty(tpl.Name, row["name"]), clean, createdAt, version); err != nil {
		log.Printf("template cache: %v", err)
		return false
	}
	if want != id {
		dropCachedTemplate(id)
		c.askTemplateDrops(server, replace)
	}
	if same {
		return c.noteTemplateStampForConfig(id, css, server, generation)
	}
	return c.adoptActiveTemplateForConfig(want, css, templateStampOf(want, css), server, generation)
}

// adoptActiveTemplate stores the theme that should be on screen and its stamp.
// The open page reloads when the stamp changes.
func (c *Client) adoptActiveTemplate(id, css, stamp string) {
	c.mu.RLock()
	server := strings.TrimRight(c.config.ServerURL, "/")
	generation := c.themeGeneration
	c.mu.RUnlock()
	_ = c.adoptActiveTemplateForConfig(id, css, stamp, server, generation)
}

// adoptActiveTemplateForConfig publishes a theme only for the server generation
// that fetched it. A late response cannot change the new server's selection.
func (c *Client) adoptActiveTemplateForConfig(id, css, stamp, server string, generation uint64) bool {
	if stamp == "" {
		stamp = templateStampOf(id, css)
	}
	c.mu.Lock()
	if !c.themeConfigCurrentLocked(server, generation) {
		c.mu.Unlock()
		return false
	}
	changed := c.config.TemplateID != id
	c.config.TemplateID = id
	c.templateStamp = stamp
	c.mu.Unlock()
	if changed {
		if err := c.saveConfig(); err != nil {
			log.Printf("template selection: %v", err)
		}
	}
	return true
}

// ensureTemplateAvailable reports whether this appearance can be applied now.
// Shipped appearances are always available. An uploaded theme must already be on
// this client, or the server must still answer with its stylesheet.
func (c *Client) ensureTemplateAvailable(id string) bool {
	if id == "" || templates.IsBuiltin(id) {
		return true
	}
	if !templates.ValidTemplateID(id) {
		return false
	}
	if _, ok := loadCachedTemplate(id); ok {
		return true
	}
	c.mu.RLock()
	server := strings.TrimRight(c.config.ServerURL, "/")
	c.mu.RUnlock()
	tpl, code, err := c.fetchRemoteTemplate(server, id)
	if err != nil || code != http.StatusOK {
		return false
	}
	if err := storeCachedTemplateVersion(id, tpl.Name, tpl.CSS, tpl.CreatedAt, tpl.Version); err != nil {
		log.Printf("template cache: %v", err)
		return false
	}
	return true
}

// templateCSS returns the extra stylesheet for the selected appearance.
// light is the page itself. dark and waste are the built-in skins. An uploaded theme
// already retrieved is applied from the local copy, so choosing it does not
// download the stylesheet again. The server is asked only when that copy is
// missing. The download is then stored. A theme the server says is gone is
// not applied. A later list or revision read drops a local copy the server
// no longer has.
func (c *Client) templateCSS(server, id string) string {
	id = strings.TrimSpace(id)
	if id == "" || id == "light" {
		return ""
	}
	if b, ok := templates.Lookup(id); ok {
		return escapeTemplateCSS(b.CSS)
	}
	if cached, ok := loadCachedTemplate(id); ok {
		return escapeTemplateCSS(cached.CSS)
	}
	tpl, code, err := c.fetchRemoteTemplate(server, id)
	if err == nil && code == http.StatusOK {
		if storeErr := storeCachedTemplateVersion(id, tpl.Name, tpl.CSS, tpl.CreatedAt, tpl.Version); storeErr != nil {
			log.Printf("template cache: %v", storeErr)
			if _, clean, sanErr := templates.Sanitize("", tpl.CSS); sanErr == nil {
				return escapeTemplateCSS(clean)
			}
			return ""
		}
		if cached, ok := loadCachedTemplate(id); ok {
			return escapeTemplateCSS(cached.CSS)
		}
		return ""
	}
	if code == http.StatusNotFound {
		dropCachedTemplate(id)
		return ""
	}
	return ""
}

// handleTemplateList returns the appearances the server offers.
// Shipped appearances are always included. When the server cannot be reached,
// themes this client already retrieved stay in the list.
// A second caller waits for the read already running, so a slow host is not
// asked again for the same list and the same theme reports.
func (c *Client) handleTemplateList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if body, ok := c.waitTemplateList(r); ok {
		if len(body) == 0 {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	defer c.finishTemplateList()
	fromServer := false
	var remote []map[string]string
	history := map[string][]templates.Upload{}
	reported := []string{}
	themeReports := []templateReportLine{}
	c.mu.RLock()
	server := strings.TrimRight(c.config.ServerURL, "/")
	c.mu.RUnlock()
	themeModerator := false
	if server != "" {
		c.noteTemplateListRequest()
		ctx, cancel := context.WithTimeout(context.Background(), serverHTTPTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.signedTemplateListURL(server), nil)
		if err == nil {
			if resp, err := httpClient.Do(req); err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					var body struct {
						Templates      []map[string]string `json:"templates"`
						History        json.RawMessage     `json:"history"`
						Reported       []string            `json:"reported"`
						ThemeModerator bool                `json:"theme_moderator"`
					}
					// The list is names, upload lines, and reported theme ids.
					// A bound stops a huge body from being kept for the tooltip.
					if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body) == nil {
						remote = body.Templates
						history = clipTemplateHistory(body.History)
						reported = clipReportedIDs(body.Reported)
						themeModerator = body.ThemeModerator
						fromServer = true
					}
				}
			}
		}
	}
	c.mu.Lock()
	c.themeModerator = themeModerator
	c.mu.Unlock()
	if !fromServer {
		remote = listCachedTemplates()
	}
	shown, replace := templates.Collapse(remote)
	if fromServer {
		c.askTemplateDrops(server, replace)
		c.rememberListedTemplates(server, shown)
		themeReports = c.fetchTemplateReports(server, themeModerator)
	}
	if themeReports == nil {
		themeReports = []templateReportLine{}
	}
	merged := templates.Merge(shown)
	for i := range merged {
		merged[i]["name"] = templates.CapitalizeName(merged[i]["name"])
		// Only a signed peer id is the user who uploaded the theme.
		if !templateUploaderID(merged[i]["uploader"]) {
			merged[i]["uploader"] = ""
		}
	}
	body, err := json.Marshal(map[string]any{
		"templates":     merged,
		"from_server":   fromServer,
		"replaced":      replace,
		"history":       history,
		"reported":      reported,
		"theme_reports": themeReports,
	})
	if err != nil {
		http.Error(w, "templates", http.StatusInternalServerError)
		return
	}
	body = append(body, '\n')
	c.storeTemplateList(body)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// signedTemplateListURL is GET /v1/templates. When this client has an identity,
// the query carries a signature so the server can say whether this peer
// moderates themes. An unsigned list stays valid and omits that flag.
func (c *Client) signedTemplateListURL(server string) string {
	base := strings.TrimRight(server, "/") + "/v1/templates"
	peer, pub, sig, ts := c.signTemplate(protocol.TemplateRolePayload())
	if peer == "" || sig == "" {
		return base
	}
	query := url.Values{}
	query.Set("peer_id", peer)
	query.Set("timestamp", fmt.Sprintf("%d", ts))
	query.Set("signature", sig)
	query.Set("public_key", pub)
	return base + "?" + query.Encode()
}

// waitTemplateList returns the reply of a theme-list read already running.
// ok is false when this caller must perform the read itself.
func (c *Client) waitTemplateList(r *http.Request) ([]byte, bool) {
	c.templateListMu.Lock()
	if !c.templateListBusy {
		c.templateListBusy = true
		c.templateListDone = make(chan struct{})
		c.templateListMu.Unlock()
		return nil, false
	}
	done := c.templateListDone
	c.templateListMu.Unlock()
	select {
	case <-done:
	case <-r.Context().Done():
		return nil, true
	}
	c.templateListMu.Lock()
	body := append([]byte(nil), c.templateListBody...)
	c.templateListMu.Unlock()
	return body, true
}

// finishTemplateList releases callers waiting on the current theme-list read.
func (c *Client) finishTemplateList() {
	c.templateListMu.Lock()
	done := c.templateListDone
	c.templateListBusy = false
	c.templateListDone = nil
	c.templateListMu.Unlock()
	if done != nil {
		close(done)
	}
}

// storeTemplateList keeps the last theme-list reply for a caller that waited.
func (c *Client) storeTemplateList(body []byte) {
	c.templateListMu.Lock()
	c.templateListBody = append([]byte(nil), body...)
	c.templateListMu.Unlock()
}

// clipTemplateHistory keeps the last uploads of each theme name.
// A line is the template id, the time, and add or update. A stylesheet is
// never accepted here. A list of bare times has no id, so it is dropped.
func clipTemplateHistory(raw json.RawMessage) map[string][]templates.Upload {
	out := map[string][]templates.Upload{}
	if len(raw) == 0 || string(raw) == "null" {
		return out
	}
	var objects map[string][]templates.Upload
	if json.Unmarshal(raw, &objects) != nil {
		return out
	}
	names := make([]string, 0, len(objects))
	for name := range objects {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if len(out) >= 256 {
			break
		}
		label := templates.CapitalizeName(name)
		if label == "" || len(label) > 200 {
			continue
		}
		var kept []templates.Upload
		for _, row := range objects[name] {
			if !templates.ValidTemplateID(row.ID) || !templates.ValidUploadOp(row.Op) || row.At <= 0 || row.At > 4_000_000_000 {
				continue
			}
			kept = append(kept, templates.Upload{ID: row.ID, At: row.At, Op: row.Op})
			if len(kept) >= templates.TemplateHistoryCap {
				break
			}
		}
		if len(kept) == 0 {
			continue
		}
		out[label] = kept
	}
	return out
}

// askTemplateDrops tells the server to delete older copies of one theme name.
// The same set is sent once. When the selected appearance is one of those
// older copies, the selection moves to the copy that is kept.
func (c *Client) askTemplateDrops(server string, replace map[string]string) {
	if len(replace) == 0 || server == "" {
		return
	}
	ids := make([]string, 0, len(replace))
	for id := range replace {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	key := strings.Join(ids, ",")
	c.mu.Lock()
	if c.templateDropKey == key {
		c.mu.Unlock()
		return
	}
	identity := c.identity
	needSave := false
	if keep, ok := replace[c.config.TemplateID]; ok && keep != "" && keep != c.config.TemplateID {
		c.config.TemplateID = keep
		needSave = true
	}
	c.mu.Unlock()
	if needSave {
		if err := c.saveConfig(); err != nil {
			log.Printf("template selection: %v", err)
		}
	}
	if identity == nil {
		log.Printf("template drop: missing peer identity")
		return
	}
	stamp := client.SignStamp(protocol.TemplateScope, "template-drop|"+key, identity)
	body, err := json.Marshal(map[string]any{
		"drop":       ids,
		"peer_id":    identity.ID,
		"timestamp":  stamp.Timestamp,
		"signature":  stamp.Signature,
		"public_key": stamp.PublicKey,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), serverHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/v1/templates/drop", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		log.Printf("template drop: %v", err)
		return
	}
	defer resp.Body.Close()
	// Do not drain an unbounded error body from a remote server. Closing the
	// response without reusing the connection is safer than trusting its size.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusTooManyRequests {
		log.Printf("template drop: %s", resp.Status)
		return
	}
	if resp.StatusCode != http.StatusOK {
		log.Printf("template drop: %s", resp.Status)
	}
	c.mu.Lock()
	c.templateDropKey = key
	c.mu.Unlock()
}

// handleSetTemplate stores the optional appearance id.
// An uploaded theme is accepted when this client already has its stylesheet,
// or when the server can still provide it. A missing server does not block
// a theme that was already retrieved.
func (c *Client) handleSetTemplate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(r, 1024, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = "light"
	}
	if !templates.IsBuiltin(id) && !templates.ValidTemplateID(id) {
		http.Error(w, "identifiant invalide", http.StatusBadRequest)
		return
	}
	if !c.ensureTemplateAvailable(id) {
		http.Error(w, "thème indisponible", http.StatusConflict)
		return
	}
	c.mu.Lock()
	c.config.TemplateID = id
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleUploadTemplate sends one archive to the server.
func (c *Client) handleUploadTemplate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	c.mu.RLock()
	server := strings.TrimRight(c.config.ServerURL, "/")
	c.mu.RUnlock()
	// Bound the complete multipart request, not just the file after it has
	// been parsed. The overhead covers the form fields and MIME framing.
	r.Body = http.MaxBytesReader(w, r.Body, int64(templates.MaxZipSize)+64*1024)
	if err := r.ParseMultipartForm(2 << 20); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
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
	if templates.ReservedName(name) {
		http.Error(w, "nom réservé", http.StatusBadRequest)
		return
	}
	// forward to server (server will extract + sanitize)
	data, err := io.ReadAll(io.LimitReader(file, int64(templates.MaxZipSize)+1))
	if err != nil {
		http.Error(w, "archive read failed", http.StatusBadRequest)
		return
	}
	if len(data) > templates.MaxZipSize {
		http.Error(w, "archive too large", http.StatusRequestEntityTooLarge)
		return
	}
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
	resp, err := httpClient.Post(server+"/v1/templates", "application/json", bytes.NewReader(jb))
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
}
