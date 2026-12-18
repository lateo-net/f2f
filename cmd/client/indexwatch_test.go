package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestShareStampChangedIgnoresAnUnchangedFile checks that a matching size
// and date does not ask for an index, and that a new, edited, or removed
// file does. The file bytes are not part of the comparison.
func TestShareStampChangedIgnoresAnUnchangedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("aa"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	indexed := map[string]fileStamp{
		filepath.Clean(path): {size: info.Size(), mtime: info.ModTime().Unix()},
	}
	changed, err := shareStampChanged(dir, indexed, nil)
	if err != nil || changed {
		t.Fatalf("unchanged changed=%v err=%v", changed, err)
	}
	if err := os.WriteFile(path, []byte("bbb"), 0600); err != nil {
		t.Fatal(err)
	}
	// A same-second rewrite can keep the old modification time. Push it back
	// so the date is the signal, which is what the check is allowed to use.
	past := time.Now().Add(-2 * time.Second)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	changed, err = shareStampChanged(dir, indexed, nil)
	if err != nil || !changed {
		t.Fatalf("edited changed=%v err=%v", changed, err)
	}
	fresh, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	indexed[filepath.Clean(path)] = fileStamp{size: fresh.Size(), mtime: fresh.ModTime().Unix()}
	extra := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(extra, []byte("b"), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err = shareStampChanged(dir, indexed, nil)
	if err != nil || !changed {
		t.Fatalf("new file changed=%v err=%v", changed, err)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	indexed[filepath.Join(dir, "gone.txt")] = fileStamp{size: 1, mtime: 1}
	changed, err = shareStampChanged(dir, indexed, nil)
	if err != nil || !changed {
		t.Fatalf("removed file changed=%v err=%v", changed, err)
	}
}

// TestShareStampChangedLeavesOtherTrees checks that a file outside the share
// does not force a pass, and that a pause does not either.
func TestShareStampChangedLeavesOtherTrees(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	indexed := map[string]fileStamp{
		filepath.Clean(path):          {size: info.Size(), mtime: info.ModTime().Unix()},
		filepath.Join(dir, "..", "z"): {size: 1, mtime: 1},
	}
	changed, err := shareStampChanged(dir, indexed, nil)
	if err != nil || changed {
		t.Fatalf("outside file changed=%v err=%v", changed, err)
	}
	changed, err = shareStampChanged(dir, indexed, func() bool { return true })
	if err != nil || changed {
		t.Fatalf("paused changed=%v err=%v", changed, err)
	}
}

// TestMaybeReindexSkipsWhenAnIndexIsRunning checks that a periodic check
// does not start a second pass while one is already marked running.
func TestMaybeReindexSkipsWhenAnIndexIsRunning(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: dir}}
	c.indexJobs = 1
	c.maybeReindexShared()
	if len(c.fileIdx) != 0 {
		t.Fatalf("index started while busy: %d", len(c.fileIdx))
	}
}

// TestIndexPollIntervalIsEightMinutes locks the cadence the user asked for.
func TestIndexPollIntervalIsEightMinutes(t *testing.T) {
	if indexPollInterval != 8*time.Minute || indexPollInterval%(8*time.Second) != 0 {
		t.Fatalf("poll %s", indexPollInterval)
	}
}
