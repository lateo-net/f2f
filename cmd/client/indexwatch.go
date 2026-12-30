package main

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"f2f/internal/files"
)

// indexPollInterval is how often shared directories are checked.
// A configured index_poll_seconds replaces it.
// The check does not read file bytes.
const indexPollInterval = 16 * time.Minute

// fileStamp is the cheap identity of one indexed file.
// Size and modification time show a new, edited, or replaced file
// without hashing its contents.
type fileStamp struct {
	size      int64
	mtime     int64
	mtimeNano int64 // local nanosecond metadata; zero means an older cached row
}

// errShareChanged stops the stamp walk once one difference is enough.
var errShareChanged = errors.New("share changed")

// watchSharedDirs checks the shared directories on a fixed cadence.
// A quiet tree does not start an index. A tree that changed starts one
// incremental pass, and only when no index is already running.
func (c *Client) watchSharedDirs() {
	interval := indexPollInterval
	c.mu.RLock()
	if c.config.IndexPollSeconds > 0 {
		interval = time.Duration(c.config.IndexPollSeconds) * time.Second
	}
	c.mu.RUnlock()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		c.maybeReindexShared()
	}
}

// indexBusy reports whether an index pass is already running.
func (c *Client) indexBusy() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.indexJobs > 0
}

// downloadFolderShared reports whether a finished download lands in a shared
// directory. The download folder itself, or a parent share that contains it,
// both count: the new file is then part of the published index.
func (c *Client) downloadFolderShared() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	dir := strings.TrimSpace(c.config.DownloadDir)
	if dir == "" {
		dir = defaultDownloadDir()
	}
	dir = filepath.Clean(dir)
	for _, sd := range c.sharedDirsForIndexLocked() {
		if sd.Path == "" {
			continue
		}
		root := filepath.Clean(sd.Path)
		if sameDir(dir, root) || pathWithin(dir, root) {
			return true
		}
	}
	return false
}

// noteSharedDownload starts an index refresh after a download finishes in a
// shared folder. Several completions close together share one pass. A pass
// already running is left alone, then the refresh runs. A paused index waits
// until the user resumes it.
func (c *Client) noteSharedDownload() {
	if c.indexStop() || !c.downloadFolderShared() {
		return
	}
	c.downloadIndexAgain.Store(true)
	if !c.downloadIndexPending.CompareAndSwap(false, true) {
		return
	}
	go c.refreshSharedDownloadIndex()
}

// refreshSharedDownloadIndex reindexes and publishes after shared downloads.
// It waits for a pass that is already walking the shares, so a file published
// during that walk is not left until the next periodic check.
func (c *Client) refreshSharedDownloadIndex() {
	defer func() {
		c.downloadIndexPending.Store(false)
		// A completion can arrive after the last check and before this flag
		// drops. Start one more refresh so that file is not left waiting.
		if c.downloadIndexAgain.Load() && !c.indexStop() && c.downloadFolderShared() && c.downloadIndexPending.CompareAndSwap(false, true) {
			go c.refreshSharedDownloadIndex()
		}
	}()
	for c.downloadIndexAgain.Swap(false) {
		if c.indexStop() || !c.downloadFolderShared() {
			return
		}
		for c.indexBusy() && !c.indexStop() {
			time.Sleep(64 * time.Millisecond)
		}
		if c.indexStop() || !c.downloadFolderShared() {
			return
		}
		c.reindexIncremental()
		c.pushIndexes()
	}
}

// maybeReindexShared starts an incremental index when a share no longer
// matches the names, sizes, and dates already stored. The comparison does
// not open the files. A pass that is already running is left alone.
func (c *Client) maybeReindexShared() {
	if c.indexStop() || c.indexBusy() {
		return
	}
	dirs := c.sharedDirsForIndex()
	c.mu.RLock()
	indexed := make(map[string]fileStamp, len(c.fileIdx))
	published := make([]files.FileMeta, 0, len(c.fileIdx))
	for _, m := range c.fileIdx {
		published = append(published, m)
		if m.Path == "" {
			continue
		}
		indexed[filepath.Clean(m.Path)] = fileStamp{size: m.Size, mtime: m.Mtime, mtimeNano: m.MtimeNano}
	}
	c.mu.RUnlock()
	for _, sd := range dirs {
		if c.indexStop() || c.indexBusy() {
			return
		}
		changed, err := shareStampChanged(sd.Path, indexed, published, dirs, c.indexStop)
		if err != nil {
			log.Printf("index check %s: %v", sd.Path, err)
			continue
		}
		if !changed {
			continue
		}
		if c.indexBusy() {
			return
		}
		log.Println("shared directory change detected, incremental reindex")
		c.reindexIncremental()
		c.pushIndexes()
		return
	}
}

// earlierShareRow returns the published row of rel from an earlier share.
// The later path may be the same bytes, which the index kept only once, or
// a different file that must stay visible under its own hash.
func earlierShareRow(published []files.FileMeta, dirs []SharedDir, rel, path string) (files.FileMeta, bool) {
	rank := shareRankForPath(dirs, path)
	var found files.FileMeta
	ok := false
	for _, meta := range published {
		if meta.Name != rel || shareRankForPath(dirs, meta.Path) >= rank {
			continue
		}
		if !ok || shareRankForPath(dirs, meta.Path) < shareRankForPath(dirs, found.Path) {
			found = meta
			ok = true
		}
	}
	return found, ok
}

// shareStampChanged reports whether root differs from indexed.
// indexed is keyed by cleaned absolute path. published and dirs, when set,
// name the rows already kept. A later share's copy of a repeated name is
// hashed only when that path was not indexed: the same hash stays ignored,
// and a different hash is a change. Hidden names and sensitive names are
// skipped the same way as the indexer. Other file contents are not hashed;
// the no-follow metadata check only validates the opened path. Walk and
// metadata errors are returned so a failed check cannot look like an
// unchanged tree. stop aborts the walk and reports no change, so a pause
// does not start a pass.
func shareStampChanged(root string, indexed map[string]fileStamp, published []files.FileMeta, dirs []SharedDir, stop func() bool) (bool, error) {
	guard, err := files.NewRootGuard(root)
	if err != nil {
		return false, err
	}
	seen := map[string]bool{}
	err = filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if stop != nil && stop() {
			return files.ErrPaused
		}
		if walkErr != nil {
			return walkErr
		}
		if info == nil {
			return errors.New("index check returned no file info")
		}
		if info.IsDir() {
			if strings.HasPrefix(info.Name(), ".") && path != root {
				return filepath.SkipDir
			}
			if skipDir, _ := files.IndexSkip(root, path, info); skipDir {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil
		}
		if strings.HasPrefix(info.Name(), ".") {
			return nil
		}
		if _, skipFile := files.IndexSkip(root, path, info); skipFile {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if _, err := guard.RegularFileInfo(rel); err != nil {
			return err
		}
		key := filepath.Clean(path)
		if _, indexedPath := indexed[key]; !indexedPath {
			if earlier, kept := earlierShareRow(published, dirs, rel, key); kept {
				hash, opened, hashErr := guard.HashRegular(rel)
				if hashErr != nil {
					return hashErr
				}
				if hash == earlier.Hash && opened.Size() == earlier.Size {
					// The same bytes are already published from an earlier share.
					return nil
				}
				return errShareChanged
			}
		}
		prev, ok := indexed[key]
		if !ok || prev.size != info.Size() || prev.mtime != info.ModTime().Unix() || (prev.mtimeNano != 0 && prev.mtimeNano != info.ModTime().UnixNano()) {
			return errShareChanged
		}
		seen[key] = true
		return nil
	})
	if guardErr := guard.Validate(); guardErr != nil {
		return false, guardErr
	}
	if errors.Is(err, errShareChanged) {
		return true, nil
	}
	if errors.Is(err, files.ErrPaused) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	root = filepath.Clean(root)
	for path := range indexed {
		if seen[path] {
			continue
		}
		if pathWithin(path, root) {
			return true, nil
		}
	}
	return false, nil
}
