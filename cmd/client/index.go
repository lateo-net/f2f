package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"f2f/internal/client"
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
	b, err := json.Marshal(c.fileIdx)
	if err != nil {
		return err
	}
	return os.WriteFile(statePath("f2f-index.json"), b, 0600)
}

// sharedDirsForIndex returns the shares eligible for indexing. Roots rejected
// while loading an older configuration stay visible in the configuration file
// but cannot publish or upload files until they are added again safely.
func (c *Client) sharedDirsForIndex() []SharedDir {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sharedDirsForIndexLocked()
}

// sharedDirsForIndexLocked returns the eligible shares while the caller holds
// c.mu. Keeping this snapshot helper separate lets search publication use the
// same configuration snapshot without recursively taking the client lock.
func (c *Client) sharedDirsForIndexLocked() []SharedDir {
	dirs := append([]SharedDir(nil), c.config.SharedDirs...)
	if c.invalidShares == nil {
		return dirs
	}
	kept := dirs[:0]
	for _, sd := range dirs {
		if !c.invalidShares[sd.Path] {
			kept = append(kept, sd)
		}
	}
	return kept
}

// shareForMeta maps a cached row to its configured share and relative name.
// The name, path, and community stamp must agree; otherwise a stale or
// hand-edited row cannot be used as an upload handle.
func (c *Client) shareForMeta(meta files.FileMeta) (string, string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.shareForMetaLocked(meta)
}

// shareForMetaLocked maps a cached row using the current configuration snapshot.
// The caller holds c.mu; search publication uses this to avoid offering a row
// after its share or community scope has been removed.
func (c *Client) shareForMetaLocked(meta files.FileMeta) (string, string, bool) {
	return shareForMetaInDirs(meta, c.sharedDirsForIndexLocked())
}

// shareForMetaInDirs maps a row against an explicit share snapshot. It is kept
// separate from Client so a share-removal transaction can compare the old and
// new configurations without taking c.mu recursively.
func shareForMetaInDirs(meta files.FileMeta, dirs []SharedDir) (string, string, bool) {
	if meta.Path == "" || meta.Name == "" || !filepath.IsAbs(meta.Path) {
		return "", "", false
	}
	if meta.Path != filepath.Clean(meta.Path) || meta.Name != filepath.Clean(meta.Name) {
		return "", "", false
	}
	path := filepath.Clean(meta.Path)
	name := filepath.Clean(meta.Name)
	bestLength := -1
	bestRoot, bestName := "", ""
	for _, sd := range dirs {
		if sd.Community != meta.Community || !filepath.IsAbs(sd.Path) {
			continue
		}
		root := filepath.Clean(sd.Path)
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || rel != name {
			continue
		}
		if len(root) > bestLength {
			bestLength = len(root)
			bestRoot, bestName = root, rel
		}
	}
	return bestRoot, bestName, bestRoot != ""
}

// pathWithinRoot reports whether path is root or one of its descendants. It is
// used only to invalidate cached rows after a share snapshot changes.
func pathWithinRoot(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// removedShareRoot reports whether path belonged to a share entry that is no
// longer present in the current eligible snapshot. The comparison includes the
// community scope, so changing a root's scope also triggers invalidation.
func removedShareRoot(before, current []SharedDir, path string) bool {
	for _, old := range before {
		stillPresent := false
		for _, now := range current {
			if filepath.Clean(old.Path) == filepath.Clean(now.Path) && old.Community == now.Community {
				stillPresent = true
				break
			}
		}
		if !stillPresent && pathWithinRoot(old.Path, path) {
			return true
		}
	}
	return false
}

// purgeIndexForShareChangeLocked removes cached rows and local search hits that
// lost their share when before was replaced by the current configuration. Rows
// still eligible through another share are retained. The caller holds c.mu.
func (c *Client) purgeIndexForShareChangeLocked(before []SharedDir) {
	current := c.sharedDirsForIndexLocked()
	removedNames := make(map[string]bool)
	removedPaths := make(map[string]bool)
	changed := false
	for name, meta := range c.fileIdx {
		if meta.Path == "" || !removedShareRoot(before, current, meta.Path) {
			continue
		}
		if _, _, eligible := shareForMetaInDirs(meta, current); eligible {
			continue
		}
		delete(c.fileIdx, name)
		removedNames[name] = true
		removedPaths[filepath.Clean(meta.Path)] = true
		changed = true
	}
	if changed {
		c.rebuildSearchIndexLocked()
	}
	for key, hits := range c.searchResults {
		kept := hits[:0]
		for _, hit := range hits {
			drop := false
			if hit.Local && hit.Path != "" && removedShareRoot(before, current, hit.Path) {
				cleanPath := filepath.Clean(hit.Path)
				drop = removedNames[hit.Name] || removedPaths[cleanPath]
				if !drop {
					// A legacy result can outlive its fileIdx row. It is still
					// removable when no current row has the same name and path.
					stillIndexed := false
					for _, meta := range c.fileIdx {
						if meta.Name == hit.Name && meta.Community == hit.CommunityID && filepath.Clean(meta.Path) == cleanPath {
							stillIndexed = true
							break
						}
					}
					drop = !stillIndexed
				}
			}
			if !drop {
				kept = append(kept, hit)
			}
		}
		c.searchResults[key] = kept
	}
}

// stampShare rechecks size and modification time before an index is published.
// The stricter open used by GET stays in validatedShare.
func (c *Client) stampShare(meta files.FileMeta) (string, string, bool) {
	root, rel, ok := c.shareForMeta(meta)
	if !ok {
		return "", "", false
	}
	info, err := os.Lstat(meta.Path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || files.MultipleLinks(info) {
		return "", "", false
	}
	if info.Size() != meta.Size || info.ModTime().Unix() != meta.Mtime {
		return "", "", false
	}
	return root, rel, true
}

// validatedShare rechecks a row immediately before it is published or sent.
// Size and modification time must still match the opened file, so a replaced
// path cannot reuse an old index row as permission to disclose new contents.
func (c *Client) validatedShare(meta files.FileMeta) (string, string, bool) {
	root, rel, ok := c.shareForMeta(meta)
	if !ok {
		return "", "", false
	}
	info, err := files.RegularFileInfo(root, rel)
	if err != nil || info.Size() != meta.Size || info.ModTime().Unix() != meta.Mtime {
		return "", "", false
	}
	return root, rel, true
}

// cachedShareInfo classifies one cached row without changing it. A missing
// file or a configuration mismatch is stale and can be rebuilt; an I/O or
// no-follow error is transient and must not be persisted as a filtered cache.
// The returned info also carries nanosecond metadata for the watcher.
func (c *Client) cachedShareInfo(meta files.FileMeta) (os.FileInfo, bool, bool) {
	if meta.Path == "" || meta.Name == "" || !filepath.IsAbs(meta.Path) ||
		meta.Path != filepath.Clean(meta.Path) || meta.Name != filepath.Clean(meta.Name) {
		return nil, true, false
	}
	root, rel, ok := c.shareForMeta(meta)
	if !ok {
		return nil, true, false
	}
	info, err := files.RegularFileInfo(root, rel)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true, false
		}
		return nil, true, true
	}
	if info.Size() != meta.Size || info.ModTime().Unix() != meta.Mtime {
		return info, true, false
	}
	return info, false, false
}

// loadIndex restores the local file index from disk.
// Returns false if the cache is missing, unreadable, or only partly validated.
// A cache with stale rows is filtered for safe, deterministic cases and stays
// loaded, marked incomplete, so the next pass rehashes only those files.
// Transient validation failures leave the original cache untouched.
func (c *Client) loadIndex() bool {
	b, err := os.ReadFile(statePath("f2f-index.json"))
	if err != nil {
		c.mu.Lock()
		c.indexIncomplete = true
		c.mu.Unlock()
		return false
	}
	var idx map[string]files.FileMeta
	if err := json.Unmarshal(b, &idx); err != nil || idx == nil {
		c.mu.Lock()
		c.indexIncomplete = true
		c.mu.Unlock()
		return false
	}
	dropped := 0
	invalidPaths := false
	transient := false
	for name, meta := range idx {
		if files.SensitiveMeta(meta.Name, meta) {
			delete(idx, name)
			dropped++
			invalidPaths = true
			continue
		}
		if !indexKeyMatches(name, meta) {
			delete(idx, name)
			dropped++
			invalidPaths = true
			continue
		}
		info, invalid, transientError := c.cachedShareInfo(meta)
		if invalid {
			invalidPaths = true
			if transientError {
				transient = true
				// Keep the row in memory, but do not save a filtered cache or
				// publish the remaining rows as a complete index.
				continue
			}
			delete(idx, name)
			dropped++
			continue
		}
		meta.MtimeNano = info.ModTime().UnixNano()
		idx[name] = meta
	}
	c.mu.Lock()
	c.fileIdx = normalizeIndexKeys(idx)
	c.indexIncomplete = invalidPaths || transient
	c.rebuildSearchIndexLocked()
	c.mu.Unlock()
	if dropped > 0 && !transient {
		log.Printf("local index: dropped %d stale or sensitive row(s)", dropped)
		if err := c.saveIndex(); err != nil {
			log.Printf("save index: %v", err)
		}
	} else if transient {
		log.Printf("local index: validation incomplete; keeping cache for rebuild")
	}
	log.Printf("loaded %d files from local index cache", len(idx))
	// A parsed cache stays usable. Dropped rows leave the snapshot incomplete,
	// and the caller refreshes only the files that changed.
	return !transient
}

// beginIndex marks that an index pass is running.
// The clock starts only for the first overlapping pass.
func (c *Client) beginIndex() {
	c.mu.Lock()
	if c.indexJobs == 0 {
		c.indexStarted = time.Now()
		c.indexHashed.Store(0)
		log.Printf("index workers %d", files.IndexWorkers())
	}
	c.indexJobs++
	c.mu.Unlock()
}

// noteIndexedFile records one file whose contents were hashed in this pass.
func (c *Client) noteIndexedFile(int64) {
	c.indexHashed.Add(1)
}

// rebuildSearchIndexLocked refreshes the name and trigram maps from fileIdx.
// The caller holds c.mu.
func (c *Client) rebuildSearchIndexLocked() {
	c.trigramIdx = make(map[string][]string)
	c.nameIdx = make(map[string][]files.FileMeta, len(c.fileIdx))
	for _, meta := range c.fileIdx {
		c.nameIdx[meta.Name] = append(c.nameIdx[meta.Name], meta)
		if len(c.fileIdx) >= trigramThreshold {
			c.updateTrigram(meta.Name)
		}
	}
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
	go func() {
		c.reindexIncremental()
		c.pushIndexes()
	}()
}

// reindexIncremental updates the index only for new, modified, or deleted files.
// A failed or paused pass is transactional: it keeps the previous index instead
// of deleting rows merely because a walk or a hash could not be completed.
func (c *Client) reindexIncremental() {
	c.reindexIncrementalWithStop(c.indexStop)
}

// reindexIncrementalWithStop is the incremental pass with an injectable stop
// check. The production caller uses the user pause; tests use it to stop a walk
// at a known file without racing a goroutine.
func (c *Client) reindexIncrementalWithStop(stop func() bool) {
	c.indexPassMu.Lock()
	defer c.indexPassMu.Unlock()
	if stop() {
		return
	}
	c.beginIndex()
	defer c.endIndex()
	dirs := c.sharedDirsForIndex()
	c.mu.RLock()
	old := make(map[string]files.FileMeta, len(c.fileIdx))
	next := make(map[string]files.FileMeta, len(c.fileIdx))
	for k, v := range c.fileIdx {
		old[k] = v
		next[k] = v
	}
	c.mu.RUnlock()

	seen := make(map[string]bool)
	oldByPath := make(map[string]files.FileMeta, len(old))
	for _, meta := range old {
		if meta.Path != "" {
			oldByPath[filepath.Clean(meta.Path)] = meta
		}
	}
	// The hash identifies the bytes. The same name with the same hash is one
	// row. The same name with another hash stays as its own row.
	owners := make(map[string]files.FileMeta)
	changed := false
	paused := false
	failed := false
	skipped := 0
	duplicates := duplicateIndexLog{}

	for _, sd := range dirs {
		if stop() {
			paused = true
			break
		}
		guard, guardErr := files.NewRootGuard(sd.Path)
		if guardErr != nil {
			failed = true
			log.Printf("index %s: %v", sd.Path, guardErr)
			break
		}
		var pending []incrementalHashJob
		err := filepath.Walk(sd.Path, func(path string, info os.FileInfo, walkErr error) error {
			if stop() {
				return files.ErrPaused
			}
			if walkErr != nil {
				return walkErr
			}
			if info == nil {
				return errors.New("index walk returned no file info")
			}
			if info.IsDir() {
				if strings.HasPrefix(info.Name(), ".") && path != sd.Path {
					return filepath.SkipDir
				}
				// Not marked seen, so the cleanup below deletes a stale row.
				// SkipDir also avoids opening the files inside.
				if skipDir, _ := files.IndexSkip(sd.Path, path, info); skipDir {
					skipped++
					return filepath.SkipDir
				}
				return nil
			}
			if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
				// Do not follow links or open non-regular files during an
				// incremental pass. Leaving the row unseen removes stale data.
				return nil
			}
			if strings.HasPrefix(info.Name(), ".") {
				return nil
			}
			if _, skipFile := files.IndexSkip(sd.Path, path, info); skipFile {
				skipped++
				return nil
			}
			if files.MultipleLinks(info) {
				skipped++
				return nil
			}
			rel, relErr := filepath.Rel(sd.Path, path)
			if relErr != nil {
				return relErr
			}
			prev, exists := oldByPath[filepath.Clean(path)]
			if exists && prev.Name == rel && prev.Path == path && prev.Community == sd.Community && prev.Hash != "" && prev.Size == info.Size() && prev.Mtime == info.ModTime().Unix() && (prev.MtimeNano == 0 || prev.MtimeNano == info.ModTime().UnixNano()) {
				// The walk stamp is enough for an unchanged row. A later publish
				// and every GET still reopen the file before using it.
				seen[path] = true
				if prev.MtimeNano == 0 {
					prev.MtimeNano = info.ModTime().UnixNano()
				}
				if kept, collapsed := owners[indexContentKey(prev)]; collapsed {
					chosen, _ := chooseIndexedDuplicate(dirs, kept, prev)
					owners[indexContentKey(prev)] = chosen
				} else {
					owners[indexContentKey(prev)] = prev
				}
				return nil
			}
			pending = append(pending, incrementalHashJob{rel: rel, path: path, info: info, community: sd.Community})
			return nil
		})
		if err == nil {
			hashed, hashSkipped, hashErr := c.hashIncrementalJobs(guard, pending, stop)
			skipped += hashSkipped
			err = hashErr
			for _, m := range hashed {
				seen[m.Path] = true
				key := indexContentKey(m)
				if kept, collapsed := owners[key]; collapsed {
					chosen, _ := chooseIndexedDuplicate(dirs, kept, m)
					owners[key] = chosen
					duplicates.note(sd.Path, m.Name, true)
					changed = true
					continue
				}
				owners[key] = m
				changed = true
			}
		}
		if err == nil || errors.Is(err, files.ErrPaused) {
			if guardErr := guard.Validate(); guardErr != nil {
				err = guardErr
			}
		}
		if errors.Is(err, files.ErrPaused) {
			paused = true
			break
		}
		if err != nil {
			failed = true
			log.Printf("index %s: %v", sd.Path, err)
			break
		}
	}

	if failed {
		c.mu.Lock()
		c.indexIncomplete = true
		c.mu.Unlock()
		log.Println("incremental index pass incomplete; keeping previous index")
		return
	}
	if paused {
		c.mu.Lock()
		c.indexIncomplete = true
		c.mu.Unlock()
		log.Println("incremental index pass paused; keeping previous index")
		return
	}
	next = indexFromOwners(owners)
	for _, meta := range old {
		if meta.Path != "" && !seen[meta.Path] {
			changed = true
			break
		}
	}

	c.mu.Lock()
	// Recheck after the walk: a pause requested while the last file was being
	// hashed must not commit a snapshot or make it publishable.
	if stop() {
		c.indexIncomplete = true
		c.mu.Unlock()
		log.Println("incremental index pass paused; keeping previous index")
		return
	}
	c.fileIdx = next
	c.indexIncomplete = false
	c.rebuildSearchIndexLocked()
	c.mu.Unlock()
	if changed {
		log.Println("incremental index update")
		if err := c.saveIndex(); err != nil {
			log.Printf("save index: %v", err)
		}
	}
	if skipped > 0 {
		log.Printf("index skipped %d path(s)", skipped)
	}
	duplicates.flush()
}

// incrementalHashJob is one changed file waiting for a content hash.
type incrementalHashJob struct {
	rel       string
	path      string
	community string
	info      os.FileInfo
}

// hashIncrementalJobs hashes changed files with the same worker policy as a full pass.
// An unsafe path is skipped. Any other hash error fails the pass.
func (c *Client) hashIncrementalJobs(guard *files.RootGuard, jobs []incrementalHashJob, stop func() bool) ([]files.FileMeta, int, error) {
	if len(jobs) == 0 {
		return nil, 0, nil
	}
	workers := files.IndexWorkers()
	if workers > len(jobs) {
		workers = len(jobs)
	}
	if workers < 1 {
		workers = 1
	}
	in := make(chan incrementalHashJob)
	var (
		mu      sync.Mutex
		out     []files.FileMeta
		skipped int
		failed  error
		paused  bool
	)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range in {
				if err := files.WaitIndexTurn(stop); err != nil {
					mu.Lock()
					paused = true
					mu.Unlock()
					continue
				}
				hash, opened, hashErr := guard.HashRegular(job.rel)
				if hashErr != nil {
					mu.Lock()
					if files.UnsafePath(hashErr) {
						skipped++
					} else if failed == nil {
						failed = hashErr
					}
					mu.Unlock()
					continue
				}
				if !os.SameFile(job.info, opened) || job.info.Size() != opened.Size() || job.info.ModTime().Unix() != opened.ModTime().Unix() {
					mu.Lock()
					if failed == nil {
						failed = errors.New("file changed during incremental walk")
					}
					mu.Unlock()
					continue
				}
				meta := files.FileMeta{
					Name:      job.rel,
					Size:      opened.Size(),
					Mtime:     opened.ModTime().Unix(),
					MtimeNano: opened.ModTime().UnixNano(),
					Hash:      hash,
					Path:      job.path,
					Community: job.community,
				}
				mu.Lock()
				out = append(out, meta)
				mu.Unlock()
				c.noteIndexedFile(opened.Size())
			}
		}()
	}
	for _, job := range jobs {
		if stop != nil && stop() {
			paused = true
			break
		}
		mu.Lock()
		stopNow := paused || failed != nil
		mu.Unlock()
		if stopNow {
			break
		}
		in <- job
	}
	close(in)
	wg.Wait()
	if failed != nil {
		return nil, skipped, failed
	}
	if paused || (stop != nil && stop()) {
		return out, skipped, files.ErrPaused
	}
	return out, skipped, nil
}

// maxDuplicateIndexLogs is how many hidden duplicate names one pass writes.
// Further names are counted on one summary line.
const maxDuplicateIndexLogs = 8

// duplicateIndexLog counts relative names that two shares both contain
// with the same hash. Those copies are published once.
type duplicateIndexLog struct {
	identical int
}

// note records one repeated relative name whose hash matches the kept copy.
func (d *duplicateIndexLog) note(share, name string, identical bool) {
	if identical {
		d.identical++
	}
}

// flush writes the duplicate summary for one index pass.
func (d *duplicateIndexLog) flush() {
	if d.identical > 0 {
		log.Printf("index kept one copy of %d identical relative name(s)", d.identical)
	}
}

// shareRankForPath returns the configured position of the share that contains path.
// A longer root wins when shares nest. A path outside every share sorts last.
func shareRankForPath(dirs []SharedDir, path string) int {
	path = filepath.Clean(path)
	best := len(dirs)
	bestLen := -1
	for i, sd := range dirs {
		if sd.Path == "" || !filepath.IsAbs(sd.Path) {
			continue
		}
		root := filepath.Clean(sd.Path)
		if path != root && !strings.HasPrefix(path, root+string(os.PathSeparator)) {
			continue
		}
		if len(root) > bestLen {
			best = i
			bestLen = len(root)
		}
	}
	return best
}

// sameIndexedBytes reports whether two rows have the same size and hash.
func sameIndexedBytes(a, b files.FileMeta) bool {
	return a.Hash != "" && a.Hash == b.Hash && a.Size == b.Size
}

// indexContentKey groups rows that are the same offer: one name, one hash,
// and one community stamp. A different hash stays a different offer.
func indexContentKey(meta files.FileMeta) string {
	return meta.Name + "\x00" + meta.Hash + "\x00" + meta.Community
}

// indexCollisionKey stores a row whose name is shared with another hash.
func indexCollisionKey(meta files.FileMeta) string {
	return indexContentKey(meta)
}

// indexKeyMatches reports whether a persisted key belongs to meta.
// Older caches use the bare name. A repeated name uses the collision key.
func indexKeyMatches(key string, meta files.FileMeta) bool {
	return key == meta.Name || key == indexCollisionKey(meta)
}

// normalizeIndexKeys stores a unique name under that name, and a repeated
// name under its hash and community. Lookups scan the rows, so either key works.
func normalizeIndexKeys(idx map[string]files.FileMeta) map[string]files.FileMeta {
	counts := make(map[string]int, len(idx))
	for _, meta := range idx {
		counts[meta.Name]++
	}
	out := make(map[string]files.FileMeta, len(idx))
	for _, meta := range idx {
		key := meta.Name
		if counts[meta.Name] > 1 {
			key = indexCollisionKey(meta)
		}
		out[key] = meta
	}
	return out
}

// indexFromOwners turns the collapsed rows of one pass into a stored index.
func indexFromOwners(owners map[string]files.FileMeta) map[string]files.FileMeta {
	idx := make(map[string]files.FileMeta, len(owners))
	for _, meta := range owners {
		idx[indexCollisionKey(meta)] = meta
	}
	return normalizeIndexKeys(idx)
}

// indexRowByPath finds the cached row for one absolute file path.
func indexRowByPath(idx map[string]files.FileMeta, path string) (files.FileMeta, bool) {
	path = filepath.Clean(path)
	for _, meta := range idx {
		if filepath.Clean(meta.Path) == path {
			return meta, true
		}
	}
	return files.FileMeta{}, false
}

// chooseIndexedDuplicate picks the row kept when two shares publish the same
// name, hash, and community. The earlier share wins, so the published copy
// does not depend on walk order.
func chooseIndexedDuplicate(dirs []SharedDir, left, right files.FileMeta) (files.FileMeta, bool) {
	if shareRankForPath(dirs, right.Path) < shareRankForPath(dirs, left.Path) {
		return right, false
	}
	return left, false
}

// collapseSameHash keeps one row for each hash. The name stays visible, and
// the earlier share wins when the same bytes were indexed twice. An empty
// hash is left untouched, so an incomplete test row is not merged by accident.
func collapseSameHash(dirs []SharedDir, metas []files.FileMeta) []files.FileMeta {
	best := make(map[string]files.FileMeta, len(metas))
	order := make([]string, 0, len(metas))
	var plain []files.FileMeta
	for _, meta := range metas {
		if meta.Hash == "" {
			plain = append(plain, meta)
			continue
		}
		prev, ok := best[meta.Hash]
		if !ok {
			best[meta.Hash] = meta
			order = append(order, meta.Hash)
			continue
		}
		if shareRankForPath(dirs, meta.Path) < shareRankForPath(dirs, prev.Path) {
			best[meta.Hash] = meta
		}
	}
	out := make([]files.FileMeta, 0, len(order)+len(plain))
	for _, hash := range order {
		out = append(out, best[hash])
	}
	return append(out, plain...)
}

// fileMetaForGet finds the shared file named by a GET. A hash selects one row
// when several files share the name. Without a hash, the name must be unique.
func fileMetaForGet(idx map[string]files.FileMeta, dirs []SharedDir, name, hash, communityID string, visible func(stamp, communityID string) bool) (files.FileMeta, bool) {
	var found []files.FileMeta
	for _, meta := range idx {
		if meta.Name != name {
			continue
		}
		if hash != "" && meta.Hash != hash {
			continue
		}
		if visible != nil && !visible(meta.Community, communityID) {
			continue
		}
		found = append(found, meta)
	}
	if len(found) == 0 {
		return files.FileMeta{}, false
	}
	if hash == "" && len(found) > 1 {
		// The same bytes may be stored once per community stamp. A second
		// hash under that name is a different file, and the request must
		// name which one it wants.
		first := found[0].Hash
		for _, meta := range found[1:] {
			if meta.Hash != first {
				return files.FileMeta{}, false
			}
		}
	}
	best := found[0]
	for _, meta := range found[1:] {
		if shareRankForPath(dirs, meta.Path) < shareRankForPath(dirs, best.Path) {
			best = meta
		}
	}
	return best, true
}

// reindex rebuilds the local file index from the shared directories.
// A pause keeps the previous index: the new scan is discarded until it finishes.
func (c *Client) reindex() {
	c.reindexWithPublish(false)
}

// reindexAndPublish rebuilds the index and then forces a publication of the
// resulting snapshot. The forced send is important when only file contents or
// metadata changed: the published name fingerprint can otherwise be unchanged.
func (c *Client) reindexAndPublish() {
	c.reindexWithPublish(true)
}

// startFullReindex schedules one complete pass without blocking the UI request.
// The atomic reservation coalesces repeated clicks while a full pass is running
// or waiting for the existing index pass lock.
func (c *Client) startFullReindex() bool {
	if !c.indexFullPending.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		defer c.indexFullPending.Store(false)
		c.reindexAndPublish()
	}()
	return true
}

// reindexWithPublish performs a full scan while holding indexPassMu. When
// publish is true, publication happens before that lock is released so another
// pass cannot replace the snapshot between the scan and the forced upload.
func (c *Client) reindexWithPublish(publish bool) {
	c.indexPassMu.Lock()
	defer c.indexPassMu.Unlock()
	if c.indexStop() {
		return
	}
	c.beginIndex()
	defer c.endIndex()
	dirs := c.sharedDirsForIndex()

	if len(dirs) == 0 {
		c.mu.Lock()
		if c.indexStop() {
			c.indexIncomplete = true
			c.mu.Unlock()
			log.Println("index pass paused; keeping previous index")
			return
		}
		c.fileIdx = make(map[string]files.FileMeta)
		c.indexIncomplete = false
		c.rebuildSearchIndexLocked()
		c.mu.Unlock()
		c.saveIndex()
		// With no configured share there is no snapshot to publish. In
		// particular, a concurrent share removal must not empty remote indexes.
		return
	}

	type result struct {
		metas   []files.FileMeta
		err     error
		path    string
		comm    string
		skipped int
	}
	// One share is hashed at a time. The worker pool inside that share already
	// uses the CPUs left free for the rest of the machine.
	var results []result
	for _, sd := range dirs {
		if c.indexStop() {
			results = append(results, result{err: files.ErrPaused, path: sd.Path, comm: sd.Community})
			break
		}
		metas, skipped, err := files.IndexDirReport(sd.Path, c.indexStop, c.noteIndexedFile)
		results = append(results, result{metas, err, sd.Path, sd.Community, skipped})
		if err != nil {
			break
		}
	}

	// The hash identifies the bytes. The same name with the same hash is one
	// row. The same name with another hash stays as its own row.
	owners := make(map[string]files.FileMeta)
	paused := false
	failed := false
	skipped := 0
	duplicates := duplicateIndexLog{}
	for _, r := range results {
		skipped += r.skipped
		if errors.Is(r.err, files.ErrPaused) {
			paused = true
			continue
		}
		if r.err != nil {
			failed = true
			log.Printf("index %s: %v", r.path, r.err)
			continue
		}
		for _, m := range r.metas {
			if files.SensitiveMeta(m.Name, m) {
				continue
			}
			m.Community = r.comm
			key := indexContentKey(m)
			if kept, collapsed := owners[key]; collapsed {
				chosen, _ := chooseIndexedDuplicate(dirs, kept, m)
				owners[key] = chosen
				duplicates.note(r.path, m.Name, true)
				continue
			}
			owners[key] = m
		}
		log.Printf("indexed %d files from %s (community=%s)", len(r.metas), r.path, r.comm)
	}
	next := indexFromOwners(owners)
	if skipped > 0 {
		log.Printf("index skipped %d path(s)", skipped)
	}
	duplicates.flush()
	if paused {
		c.mu.Lock()
		c.indexIncomplete = true
		c.mu.Unlock()
		log.Println("index pass paused; keeping previous index")
		return
	}
	if failed {
		// Never replace a good index with a partial multi-root result. The
		// next pass will retry the failed share and rebuild the complete set.
		c.mu.Lock()
		c.indexIncomplete = true
		c.mu.Unlock()
		log.Println("index pass incomplete; keeping previous index")
		return
	}
	c.mu.Lock()
	// A pause requested while workers were finishing invalidates this snapshot;
	// keep the last complete index until a later pass finishes.
	if c.indexStop() {
		c.indexIncomplete = true
		c.mu.Unlock()
		log.Println("index pass paused; keeping previous index")
		return
	}
	c.fileIdx = next
	c.indexIncomplete = false
	c.rebuildSearchIndexLocked()
	c.mu.Unlock()
	c.saveIndex()
	if publish {
		c.pushIndexesFrom(true, "", nil)
	}
}

// containsFold reports a case-insensitive substring.
func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// indexPostGap is the minimum delay between two paced index POSTs to one server.
// It is a variable so tests can shorten the schedule without waiting in real time.
var indexPostGap = 31 * time.Second

// maxIndexPostRetries bounds automatic retries after a 429 response.
const maxIndexPostRetries = 3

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

// indexPushJob is one scheduled index POST and its configuration snapshot.
// attempts counts automatic retries after 429 responses.
type indexPushJob struct {
	server     string
	comm       CommunityConfig
	comms      []CommunityConfig
	generation uint64
	sum        string
	blob       []byte
	seq        uint64
	postLock   *sync.Mutex
	attempts   int
	notBefore  time.Time // earliest automatic retry, from Retry-After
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
	if !c.filesAllowed() {
		return
	}
	if !c.serverWorkAllowed() {
		c.mu.Lock()
		c.indexPushPending = true
		c.mu.Unlock()
		return
	}
	c.mu.RLock()
	if c.indexPaused.Load() {
		c.mu.RUnlock()
		log.Printf("index not published: indexing is paused")
		return
	}
	if c.indexIncomplete {
		c.mu.RUnlock()
		log.Printf("index not published: local snapshot is incomplete")
		return
	}
	server := c.config.ServerURL
	generation := c.configGeneration
	comms := append([]CommunityConfig(nil), c.config.Communities...)
	indexed := make([]files.FileMeta, 0, len(c.fileIdx))
	for _, m := range c.fileIdx {
		indexed = append(indexed, m)
	}
	c.mu.RUnlock()
	var metas []files.FileMeta
	valid := true
	for _, m := range indexed {
		if files.SensitiveMeta(m.Name, m) {
			continue
		}
		if _, _, ok := c.stampShare(m); !ok {
			// Never publish a partial index after a path stops validating.
			// Startup rebuilds invalid caches; a later replacement must do the
			// same instead of replacing the server copy with an empty list.
			valid = false
			break
		}
		metas = append(metas, m)
	}
	if !valid {
		log.Printf("index not published: a cached file no longer validates")
		return
	}
	pushed := c.readIndexPush()
	var jobs []indexPushJob
	for _, comm := range comms {
		if comm.ID == "" || (only != "" && comm.ID != only) {
			continue
		}
		list := metasForCommunity(metas, comm, comms)
		sum := indexFingerprint(list)
		record := pushed[indexPushKey(server, comm.ID)]
		if held[comm.ID] && !indexPushDue(record, sum) {
			log.Printf("index still on server for %s, not pushed", shortID(comm.ID))
			continue
		}
		if !force && !indexPushDue(record, sum) {
			log.Printf("index unchanged for %s, not pushed", shortID(comm.ID))
			continue
		}
		blob, err := index.EncryptFileIndex(comm.Secret, list)
		if err != nil {
			continue
		}
		seq, postLock := c.reserveIndexPost(comm.ID)
		jobs = append(jobs, indexPushJob{
			server: server, comm: comm, comms: comms, generation: generation,
			sum: sum, blob: blob, seq: seq, postLock: postLock,
		})
	}
	if len(jobs) > 0 {
		go c.runIndexPushBatch(jobs)
	}
}

// runIndexPushBatch sends scheduled jobs sequentially. Batches can overlap, but
// postIndexPaced serializes their HTTP requests and enforces the server gap.
// A 429 job goes to the back of the batch with a bounded retry count.
func (c *Client) runIndexPushBatch(jobs []indexPushJob) {
	for i := 0; i < len(jobs); i++ {
		job := jobs[i]
		limited := false
		var retryAfter time.Duration
		c.postIndexPaced(job, &limited, &retryAfter)
		if limited && job.attempts < maxIndexPostRetries {
			if retryAfter > 0 {
				job.notBefore = time.Now().Add(retryAfter)
			} else {
				job.notBefore = time.Time{}
			}
			job.attempts++
			jobs = append(jobs, job)
		}
	}
}

// indexPostWait computes the delay before a job. Multiple-community sends and
// retries are paced; an ordinary send for one community remains immediate.
func indexPostWait(job indexPushJob, last, communityLast, now time.Time) time.Duration {
	if len(job.comms) <= 1 && job.attempts == 0 {
		return 0
	}
	wait := indexPostGap - now.Sub(last)
	// Two gaps cover the server's per-community replacement interval as well.
	if communityWait := 2*indexPostGap - now.Sub(communityLast); communityWait > wait {
		wait = communityWait
	}
	if wait < 0 {
		return 0
	}
	return wait
}

// postIndexPaced spaces requests when a client has several communities or when
// a retry follows a 429. A single community keeps its ordinary immediate send.
// The snapshot is rechecked after the wait, and the pace lock prevents another
// batch from overtaking the request.
func (c *Client) postIndexPaced(job indexPushJob, rateLimited *bool, retryAfter *time.Duration) {
	c.indexPostPaceMu.Lock()
	defer c.indexPostPaceMu.Unlock()
	communityKey := indexPushKey(job.server, job.comm.ID)
	waitJob := job
	if c.indexPostLimited[communityKey] {
		waitJob.attempts++
	}
	wait := indexPostWait(waitJob, c.indexPostLast[job.server], c.indexPostCommunityLast[communityKey], time.Now())
	if until := time.Until(job.notBefore); until > wait {
		wait = until
	}
	if wait > 0 {
		time.Sleep(wait)
	}
	c.mu.RLock()
	current := c.indexPostCurrentLocked(job.comm, job.comms, job.server, job.generation, job.seq)
	c.mu.RUnlock()
	if !current {
		return
	}
	now := time.Now()
	if c.indexPostLast == nil {
		c.indexPostLast = make(map[string]time.Time)
	}
	if c.indexPostCommunityLast == nil {
		c.indexPostCommunityLast = make(map[string]time.Time)
	}
	c.indexPostLast[job.server] = now
	c.indexPostCommunityLast[indexPushKey(job.server, job.comm.ID)] = now
	c.postIndexWithResult(job.server, job.comm, job.comms, job.generation, job.sum, job.blob, job.seq, job.postLock, rateLimited, retryAfter)
	if rateLimited != nil && *rateLimited {
		if c.indexPostLimited == nil {
			c.indexPostLimited = make(map[string]bool)
		}
		c.indexPostLimited[communityKey] = true
	} else {
		delete(c.indexPostLimited, communityKey)
	}
}

// postIndex sends one encrypted index and records the fingerprint only on success.
// Posts for one community are serialized and carry a sequence number, so an older
// request cannot overwrite a newer snapshot or record its receipt. The status
// line is logged without the blob, so a refusal does not reveal file names.
func (c *Client) postIndex(server string, comm CommunityConfig, comms []CommunityConfig, generation uint64, sum string, blob []byte, seq uint64, postLock *sync.Mutex) {
	c.postIndexWithResult(server, comm, comms, generation, sum, blob, seq, postLock, nil, nil)
}

// postIndexWithResult is postIndex with an optional notification when the
// server answers 429. Other callers keep the original postIndex entry point.
func (c *Client) postIndexWithResult(server string, comm CommunityConfig, comms []CommunityConfig, generation uint64, sum string, blob []byte, seq uint64, postLock *sync.Mutex, rateLimited *bool, retryAfter *time.Duration) {
	if postLock == nil {
		return
	}
	postLock.Lock()
	defer postLock.Unlock()
	cid := comm.ID
	c.mu.RLock()
	current := c.indexPostCurrentLocked(comm, comms, server, generation, seq)
	c.mu.RUnlock()
	if !current {
		return
	}
	if limit := c.publishedIndexLimit(); limit > 0 && int64(len(blob)) > limit {
		log.Printf("index too large: %d bytes, server limit %d community=%s", len(blob), limit, shortID(cid))
		return
	}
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
	c.mu.RLock()
	current = c.indexPostCurrentLocked(comm, comms, server, generation, seq)
	c.mu.RUnlock()
	if !current {
		return
	}
	if !c.serverWorkAllowed() {
		c.mu.Lock()
		c.indexPushPending = true
		c.mu.Unlock()
		return
	}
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
		c.noteServerHTTPStatus(resp.StatusCode)
		if resp.StatusCode == http.StatusTooManyRequests && rateLimited != nil {
			*rateLimited = true
		}
		if resp.StatusCode == http.StatusTooManyRequests && retryAfter != nil {
			if delay, present := client.RetryAfterDuration(resp.Header, time.Now()); present {
				*retryAfter = delay
			}
		}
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
	c.markIndexPushedForConfig(comm, comms, server, generation, seq, sum)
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
	if err := decodeJSON(r, 256, &pauseReq); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	c.setIndexPaused(pauseReq.Pause)
	w.WriteHeader(http.StatusNoContent)
}

// handleReindex starts a confirmed, asynchronous full reindex. The short
// response tokens let the browser translate failures without exposing local
// paths or index contents in the response body.
func (c *Client) handleReindex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if err := decodeJSON(r, 256, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !req.Confirm {
		http.Error(w, "confirm", http.StatusBadRequest)
		return
	}
	if !c.filesAllowed() {
		http.Error(w, "recherche et partage de fichiers désactivés", http.StatusForbidden)
		return
	}
	if c.indexPaused.Load() {
		http.Error(w, "paused", http.StatusConflict)
		return
	}
	if len(c.sharedDirsForIndex()) == 0 {
		http.Error(w, "no-shares", http.StatusBadRequest)
		return
	}
	if !c.startFullReindex() {
		http.Error(w, "busy", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
