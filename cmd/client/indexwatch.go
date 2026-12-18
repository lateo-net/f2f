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
// Eight minutes is even and a multiple of eight. A configured
// index_poll_seconds replaces it. The check does not read file bytes.
const indexPollInterval = 8 * time.Minute

// fileStamp is the cheap identity of one indexed file.
// Size and modification time show a new, edited, or replaced file
// without hashing its contents.
type fileStamp struct {
	size  int64
	mtime int64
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

// maybeReindexShared starts an incremental index when a share no longer
// matches the names, sizes, and dates already stored. The comparison does
// not open the files. A pass that is already running is left alone.
func (c *Client) maybeReindexShared() {
	if c.indexStop() || c.indexBusy() {
		return
	}
	c.mu.RLock()
	dirs := append([]SharedDir(nil), c.config.SharedDirs...)
	indexed := make(map[string]fileStamp, len(c.fileIdx))
	for _, m := range c.fileIdx {
		if m.Path == "" {
			continue
		}
		indexed[filepath.Clean(m.Path)] = fileStamp{size: m.Size, mtime: m.Mtime}
	}
	c.mu.RUnlock()
	for _, sd := range dirs {
		if c.indexStop() || c.indexBusy() {
			return
		}
		changed, err := shareStampChanged(sd.Path, indexed, c.indexStop)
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
		return
	}
}

// shareStampChanged reports whether root differs from indexed.
// indexed is keyed by cleaned absolute path. Hidden names and sensitive
// names are skipped the same way as the indexer, and no file is opened.
// stop aborts the walk and reports no change, so a pause does not start a pass.
func shareStampChanged(root string, indexed map[string]fileStamp, stop func() bool) (bool, error) {
	seen := map[string]bool{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if stop != nil && stop() {
			return files.ErrPaused
		}
		if err != nil || info == nil || info.IsDir() {
			if info != nil && info.IsDir() {
				if strings.HasPrefix(info.Name(), ".") && path != root {
					return filepath.SkipDir
				}
				if skipDir, _ := files.IndexSkip(root, path, info); skipDir {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if strings.HasPrefix(info.Name(), ".") {
			return nil
		}
		if _, skipFile := files.IndexSkip(root, path, info); skipFile {
			return nil
		}
		key := filepath.Clean(path)
		seen[key] = true
		prev, ok := indexed[key]
		if !ok || prev.size != info.Size() || prev.mtime != info.ModTime().Unix() {
			return errShareChanged
		}
		return nil
	})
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
