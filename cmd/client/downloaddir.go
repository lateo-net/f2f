package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// handleDownloadDir stores the folder that receives files and whether it is shared.
func (c *Client) handleDownloadDir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Dir   string `json:"dir"`
		Share bool   `json:"share"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || strings.TrimSpace(req.Dir) == "" {
		http.Error(w, "dossier manquant", http.StatusBadRequest)
		return
	}
	if err := c.setDownloadDir(req.Dir, req.Share); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setDownloadDir saves the download folder and, when share is true, publishes it
// to every community. The previous folder is no longer shared by this checkbox.
// The configuration directory stays unshared, so the peer key and the community
// secrets are not offered for download. Sharing also passes classifyShare, so a
// download folder cannot be a system tree even if the account check changes later.
func (c *Client) setDownloadDir(dir string, share bool) error {
	clean, err := cleanDownloadDir(dir)
	if err != nil {
		return err
	}
	if share {
		if _, err := classifyShare(clean); err != nil {
			return fmt.Errorf("dossier refusé")
		}
	}
	if err := os.MkdirAll(clean, 0750); err != nil {
		return fmt.Errorf("dossier inaccessible")
	}
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("dossier inaccessible")
	}
	c.mu.Lock()
	previous := c.config.DownloadDir
	c.config.DownloadDir = clean
	c.config.ShareDownloads = share
	if previous != "" && previous != clean {
		c.dropUnrestrictedShareLocked(previous)
	}
	if share {
		c.ensureUnrestrictedShareLocked(clean)
	} else {
		c.dropUnrestrictedShareLocked(clean)
	}
	err = c.writeConfig()
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if c.indexStop() {
		return nil
	}
	c.reindex()
	c.pushIndexes()
	return nil
}

// ensureUnrestrictedShareLocked adds dir for every community when it is not already listed that way.
// The caller holds c.mu.
func (c *Client) ensureUnrestrictedShareLocked(dir string) {
	for _, sd := range c.config.SharedDirs {
		if sameDir(sd.Path, dir) && sd.Community == "" {
			return
		}
	}
	c.config.SharedDirs = append(c.config.SharedDirs, SharedDir{Path: dir})
}

// dropUnrestrictedShareLocked removes the all-communities entry for dir.
// A share limited to one community is left in place. The caller holds c.mu.
func (c *Client) dropUnrestrictedShareLocked(dir string) {
	kept := make([]SharedDir, 0, len(c.config.SharedDirs))
	for _, sd := range c.config.SharedDirs {
		if sameDir(sd.Path, dir) && sd.Community == "" {
			continue
		}
		kept = append(kept, sd)
	}
	c.config.SharedDirs = kept
}

// cleanDownloadDir accepts an absolute folder inside the account.
// The account root, the f2f configuration directory, and anything outside the
// account are refused: sharing those would publish the private key or files
// that do not belong to this user.
func cleanDownloadDir(raw string) (string, error) {
	p := filepath.Clean(strings.TrimSpace(raw))
	if p == "" || !filepath.IsAbs(p) {
		return "", fmt.Errorf("dossier refusé")
	}
	p = resolveExisting(p)
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("dossier refusé")
	}
	home = resolveExisting(filepath.Clean(home))
	if p == home || !strings.HasPrefix(p, home+string(os.PathSeparator)) {
		return "", fmt.Errorf("dossier refusé")
	}
	if cfg, err := dataDir(); err == nil {
		cfg = resolveExisting(filepath.Clean(cfg))
		if p == cfg || strings.HasPrefix(cfg, p+string(os.PathSeparator)) || strings.HasPrefix(p, cfg+string(os.PathSeparator)) {
			return "", fmt.Errorf("dossier refusé")
		}
	}
	return p, nil
}

// resolveExisting resolves symlinks on the longest existing prefix of p.
// A folder that does not exist yet keeps its cleaned name under that prefix,
// so a link cannot point the download folder at another place.
func resolveExisting(p string) string {
	cur := p
	var rest []string
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				real = filepath.Join(real, rest[i])
			}
			return filepath.Clean(real)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p)
		}
		rest = append(rest, filepath.Base(cur))
		cur = parent
	}
}

// ensureDownloadDir creates the configured folder so the settings browser can open it.
func (c *Client) ensureDownloadDir() {
	c.mu.RLock()
	dir := c.config.DownloadDir
	c.mu.RUnlock()
	if strings.TrimSpace(dir) == "" {
		return
	}
	if err := os.MkdirAll(dir, 0750); err != nil {
		log.Printf("dossier de téléchargement: %v", err)
	}
}

// defaultDownloadDir is Downloads/f2f inside the account. An empty config uses it.
func defaultDownloadDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Downloads", "f2f")
}

// downloadPartPath is the partial file for name inside the configured folder.
// Only the base name is kept, so a remote name cannot write outside that folder.
func (c *Client) downloadPartPath(name string) string {
	c.mu.RLock()
	dir := c.config.DownloadDir
	c.mu.RUnlock()
	return partFile(dir, name)
}

// partFile joins dir and the base name of the download, creating dir if needed.
func partFile(dir, name string) string {
	if strings.TrimSpace(dir) == "" {
		dir = defaultDownloadDir()
	}
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == ".." {
		base = "fichier"
	}
	_ = os.MkdirAll(dir, 0750)
	return filepath.Join(dir, base+".part")
}

// sameDir reports whether two paths name the same folder after cleaning.
func sameDir(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}
