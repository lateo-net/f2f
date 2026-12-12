package main

import (
	"os"
	"path/filepath"
	"testing"

	"f2f/internal/files"
)

// TestAcceptSearchQueryRejectsEmptyAndHuge checks the bounds that stop a
// search from dumping or scanning a whole library.
func TestAcceptSearchQueryRejectsEmptyAndHuge(t *testing.T) {
	if _, ok := acceptSearchQuery(""); ok {
		t.Fatal("empty query should be refused")
	}
	if _, ok := acceptSearchQuery("  a "); ok {
		t.Fatal("a single character should be refused")
	}
	if _, ok := acceptSearchQuery("ab\ncd"); ok {
		t.Fatal("a control character should be refused")
	}
	q, ok := acceptSearchQuery("  rapport  ")
	if !ok || q != "rapport" {
		t.Fatalf("got %q ok=%v", q, ok)
	}
	long := make([]byte, 65)
	for i := range long {
		long[i] = 'a'
	}
	if _, ok := acceptSearchQuery(string(long)); ok {
		t.Fatal("65 characters should be refused")
	}
}

// TestLinkEventOnlyOnChange checks that a steady heartbeat does not log,
// and that a change reports connected or disconnected.
func TestLinkEventOnlyOnChange(t *testing.T) {
	if got := linkEvent(false, false, true); got != "connected" {
		t.Fatalf("first success: %q", got)
	}
	if got := linkEvent(false, false, false); got != "disconnected" {
		t.Fatalf("first failure: %q", got)
	}
	if got := linkEvent(true, true, true); got != "" {
		t.Fatalf("steady link: %q", got)
	}
	if got := linkEvent(true, true, false); got != "disconnected" {
		t.Fatalf("drop: %q", got)
	}
	if got := linkEvent(true, false, true); got != "connected" {
		t.Fatalf("return: %q", got)
	}
}

// TestRevealLocationRejectsUnsharedPath checks that the UI cannot open an arbitrary folder.
func TestRevealLocationRejectsUnsharedPath(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.revealLocation("/tmp/not-a-shared-file"); err == nil {
		t.Fatal("a path outside the index should be refused")
	}
	c.fileIdx["gone"] = files.FileMeta{Name: "gone", Path: "/tmp/f2f-missing-shared-file"}
	if err := c.revealLocation("/tmp/f2f-missing-shared-file"); err == nil {
		t.Fatal("a missing indexed file should be refused before the file manager opens")
	}
}

// TestSearchKindKeepsMatchingFiles checks that a type filter drops other extensions.
func TestSearchKindKeepsMatchingFiles(t *testing.T) {
	if _, ok := acceptSearchKind("exe"); ok {
		t.Fatal("unknown type should be refused")
	}
	kind, ok := acceptSearchKind(" Image ")
	if !ok || kind != "image" {
		t.Fatalf("kind %q ok=%v", kind, ok)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.fileIdx["notes/photo.jpg"] = files.FileMeta{Name: "notes/photo.jpg", Size: 10}
	c.fileIdx["notes/photo.txt"] = files.FileMeta{Name: "notes/photo.txt", Size: 10}
	got := c.searchLocal("photo", "image")
	if len(got) != 1 || got[0].Name != "notes/photo.jpg" {
		t.Fatalf("hits %+v", got)
	}
	if !peerHitOK(files.FileMeta{Name: "a.mp3", Size: 1}, "a", "audio", 0) {
		t.Fatal("audio hit should pass")
	}
	if peerHitOK(files.FileMeta{Name: "a.mp3", Size: 1}, "a", "image", 0) {
		t.Fatal("audio hit should not pass an image filter")
	}
}

// TestReindexDoesNotStartWhenPaused checks that a pause leaves the current index untouched.
func TestReindexDoesNotStartWhenPaused(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi"), 0600); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.config.SharedDirs = []SharedDir{{Path: dir}}
	c.fileIdx["keep"] = files.FileMeta{Name: "keep"}
	c.mu.Unlock()
	c.indexPaused.Store(true)
	c.reindex()
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, ok := c.fileIdx["keep"]; !ok || len(c.fileIdx) != 1 {
		t.Fatalf("index changed while paused: %+v", c.fileIdx)
	}
}
