package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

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

// storeCachedTemplate writes one retrieved theme after the stylesheet is checked.
// light and dark stay in the client binary and are not written here.
func storeCachedTemplate(id, name, css, createdAt string) error {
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
	body, err := json.Marshal(cachedTemplate{ID: id, Name: label, CSS: clean, CreatedAt: createdAt})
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
// light and dark are added later by the appearance list.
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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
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
		ID   string `json:"id"`
		Name string `json:"name"`
		CSS  string `json:"css"`
	}
	// The sheet is capped at the size the server stores, plus the JSON wrapper.
	if err := json.NewDecoder(io.LimitReader(resp.Body, int64(templates.MaxTemplateSize)+8192)).Decode(&tpl); err != nil {
		return cachedTemplate{}, resp.StatusCode, err
	}
	if tpl.ID == "" {
		tpl.ID = id
	}
	log.Printf("template %s downloaded", id)
	return cachedTemplate{ID: tpl.ID, Name: tpl.Name, CSS: tpl.CSS}, resp.StatusCode, nil
}

// rememberListedTemplates keeps a local copy of each theme the server just listed.
// A copy already stored with the same date is left as it is. The download stops
// when the list is long or the server is slow, so the appearance menu still opens.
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
		if cached, ok := loadCachedTemplate(id); ok && cached.CreatedAt != "" && cached.CreatedAt == row["created_at"] {
			continue
		}
		// A copy stored just after a download or an upload may not have the
		// server date yet. Stamp that date instead of downloading the stylesheet again.
		if cached, ok := loadCachedTemplate(id); ok && cached.CreatedAt == "" && row["created_at"] != "" {
			if err := storeCachedTemplate(id, firstNonEmpty(cached.Name, row["name"]), cached.CSS, row["created_at"]); err != nil {
				log.Printf("template cache: %v", err)
			}
			continue
		}
		tpl, code, err := c.fetchRemoteTemplate(server, id)
		fetched++
		if err != nil || code != http.StatusOK {
			continue
		}
		if err := storeCachedTemplate(id, firstNonEmpty(tpl.Name, row["name"]), tpl.CSS, row["created_at"]); err != nil {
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
	stamp := templateStampOf(id, css)
	c.mu.Lock()
	c.templateStamp = stamp
	c.mu.Unlock()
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
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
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
// light and dark do not change on the server. A newer date downloads the
// stylesheet; the page reloads only when that stylesheet or the theme id changed.
// A theme the server no longer lists returns the page to light.
// The result is false when the server list could not be read, so the caller
// can try again when the revision is announced once more.
func (c *Client) refreshActiveTemplate() bool {
	if !c.templateCheckMu.TryLock() {
		return false
	}
	defer c.templateCheckMu.Unlock()

	c.mu.RLock()
	id := strings.TrimSpace(c.config.TemplateID)
	server := strings.TrimRight(c.config.ServerURL, "/")
	c.mu.RUnlock()
	if id == "" {
		id = "light"
	}
	if id == "light" || id == "dark" || !templates.ValidTemplateID(id) {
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
	var row map[string]string
	for _, item := range shown {
		if item["id"] == want {
			row = item
			break
		}
	}
	if row == nil {
		c.adoptActiveTemplate("light", "", "")
		return true
	}
	cached, have := loadCachedTemplate(want)
	if want == id && have && cached.CreatedAt != "" && cached.CreatedAt == row["created_at"] {
		c.noteTemplateStamp(id, escapeTemplateCSS(cached.CSS))
		return true
	}
	tpl, code, err := c.fetchRemoteTemplate(server, want)
	if code == http.StatusNotFound {
		dropCachedTemplate(want)
		c.adoptActiveTemplate("light", "", "")
		return true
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
	if err := storeCachedTemplate(want, firstNonEmpty(tpl.Name, row["name"]), clean, row["created_at"]); err != nil {
		log.Printf("template cache: %v", err)
		return false
	}
	if want != id {
		dropCachedTemplate(id)
		c.askTemplateDrops(server, replace)
	}
	if same {
		c.noteTemplateStamp(id, css)
		return true
	}
	c.adoptActiveTemplate(want, css, templateStampOf(want, css))
	return true
}

// adoptActiveTemplate stores the theme that should be on screen and its stamp.
// The open page reloads when the stamp changes.
func (c *Client) adoptActiveTemplate(id, css, stamp string) {
	if stamp == "" {
		stamp = templateStampOf(id, css)
	}
	c.mu.Lock()
	changed := c.config.TemplateID != id
	c.config.TemplateID = id
	c.templateStamp = stamp
	c.mu.Unlock()
	if changed {
		if err := c.saveConfig(); err != nil {
			log.Printf("template selection: %v", err)
		}
	}
}

// ensureTemplateAvailable reports whether this appearance can be applied now.
// light and dark are always available. An uploaded theme must already be on
// this client, or the server must still answer with its stylesheet.
func (c *Client) ensureTemplateAvailable(id string) bool {
	if id == "" || id == "light" || id == "dark" {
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
	if err := storeCachedTemplate(id, tpl.Name, tpl.CSS, ""); err != nil {
		log.Printf("template cache: %v", err)
		return false
	}
	return true
}
