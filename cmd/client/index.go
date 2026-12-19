package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"f2f/internal/files"
	"f2f/internal/index"
)

// trigrams returns the three-letter pieces of one name.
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

// updateTrigram records the trigrams of one indexed name.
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

// containsFold reports a case-insensitive substring.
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
	started := time.Now()
	resp, err := httpClient.Do(req)
	if err != nil {
		log.Printf("index push: %v", err)
		debugHTTPf("POST /v1/index community=%s failed after %s: %v", shortID(cid), time.Since(started).Round(time.Millisecond), err)
		return
	}
	responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 513))
	closeErr := resp.Body.Close()
	duration := time.Since(started).Round(time.Millisecond)
	if closeErr != nil {
		log.Printf("index push response close: %v", closeErr)
	}
	if resp.StatusCode != http.StatusNoContent {
		detail := responseSummary(responseBody)
		if readErr != nil {
			detail = strings.TrimSpace(detail + " (response body read failed: " + readErr.Error() + ")")
		}
		log.Printf("index push refused: %s community=%s", resp.Status, shortID(cid))
		if detail != "" {
			log.Printf("index push response: %s", detail)
		}
		debugHTTPf("POST /v1/index community=%s status=%s duration=%s content_type=%q server=%q", shortID(cid), resp.Status, duration, resp.Header.Get("Content-Type"), resp.Header.Get("Server"))
		return
	}
	if readErr != nil {
		log.Printf("index push response read: %v", readErr)
	}
	debugHTTPf("POST /v1/index community=%s status=%s duration=%s", shortID(cid), resp.Status, duration)
	c.markIndexPushed(cid, sum)
}

// handleIndexPause starts or stops the local file index.
func (c *Client) handleIndexPause(w http.ResponseWriter, r *http.Request) {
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
}
