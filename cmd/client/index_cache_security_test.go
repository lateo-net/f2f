package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"f2f/internal/files"
)

// TestLoadIndexDoesNotPersistTransientValidationFailure ensures a transient
// no-follow error cannot turn a cache into a smaller, apparently valid file.
func TestLoadIndexDoesNotPersistTransientValidationFailure(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "target.txt")
	if err := os.WriteFile(target, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "keep.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: root}}
	raw := map[string]files.FileMeta{
		"keep.txt": {Name: "keep.txt", Path: link, Size: info.Size(), Mtime: info.ModTime().Unix()},
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	cachePath := statePath("f2f-index.json")
	if err := os.WriteFile(cachePath, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	if c.loadIndex() {
		t.Fatal("a symlinked cache row was accepted")
	}
	after, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, encoded) {
		t.Fatal("transient validation failure rewrote the cache")
	}
	c.mu.RLock()
	incomplete := c.indexIncomplete
	c.mu.RUnlock()
	if !incomplete {
		t.Fatal("invalid cache was marked complete")
	}
}

// TestShareStampChangedDetectsSameSecondChange checks that the local
// nanosecond stamp catches an edit which Unix-second metadata alone misses.
func TestShareStampChangedDetectsSameSecondChange(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "same.txt")
	if err := os.WriteFile(path, []byte("aa"), 0600); err != nil {
		t.Fatal(err)
	}
	first := time.Unix(100, 100)
	if err := os.Chtimes(path, first, first); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	indexed := map[string]fileStamp{
		filepath.Clean(path): {size: info.Size(), mtime: info.ModTime().Unix(), mtimeNano: info.ModTime().UnixNano()},
	}
	second := time.Unix(100, 200)
	if err := os.Chtimes(path, second, second); err != nil {
		t.Fatal(err)
	}
	changed, err := shareStampChanged(root, indexed, nil, nil, nil)
	if err != nil || !changed {
		t.Fatalf("same-second edit was missed: changed=%v err=%v", changed, err)
	}
}
