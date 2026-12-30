package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// TestRateLimitedSearchStillInvalidatesOlderWork checks that even a refused
// UI search cannot leave an older asynchronous result refresh alive.
func TestRateLimitedSearchStillInvalidatesOlderWork(t *testing.T) {
	c := &Client{
		searchResults:    map[string][]SearchHit{"latest": {{Name: "old.txt"}}},
		searchGeneration: 4,
		searchQuery:      "old",
		lastUISearch:     time.Now(),
	}
	req := httptest.NewRequest(http.MethodPost, "/search", strings.NewReader(`{"query":"new query"}`))
	rec := httptest.NewRecorder()
	c.handleSearchUI(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("rate-limited response = %d", rec.Code)
	}
	if c.searchGeneration != 5 {
		t.Fatalf("search generation = %d, want 5", c.searchGeneration)
	}
	if len(c.searchResults["latest"]) != 0 {
		t.Fatalf("old results survived a new request: %+v", c.searchResults["latest"])
	}
}

// TestLinkEventOnlyOnChange checks that a steady heartbeat does not log,
// and that a change reports connected or disconnected with the server address.
func TestLinkEventOnlyOnChange(t *testing.T) {
	local := "http://localhost:8080"
	hosted := "https://www.lateo.net/f2f"
	if got := linkEvent(false, false, true, "", local); got != "connected to "+local {
		t.Fatalf("first success: %q", got)
	}
	if got := linkEvent(false, false, false, "", local); got != "disconnected from "+local {
		t.Fatalf("first failure: %q", got)
	}
	if got := linkEvent(true, true, true, local, local); got != "" {
		t.Fatalf("steady link: %q", got)
	}
	if got := linkEvent(true, true, false, local, local); got != "disconnected from "+local {
		t.Fatalf("drop: %q", got)
	}
	if got := linkEvent(true, false, true, local, local); got != "connected to "+local {
		t.Fatalf("return: %q", got)
	}
	if got := linkEvent(true, true, true, local, hosted); got != "connected to "+hosted {
		t.Fatalf("server switch: %q", got)
	}
}

// TestLinkServerDropsSecrets checks that a link log keeps the host and path
// and leaves out a password, a query, and a line break.
func TestLinkServerDropsSecrets(t *testing.T) {
	if got := linkServer("https://user:secret@www.lateo.net/f2f/?x=1#frag"); got != "https://www.lateo.net/f2f" {
		t.Fatalf("cleaned: %q", got)
	}
	if got := linkServer("http://localhost:8080/"); got != "http://localhost:8080" {
		t.Fatalf("local: %q", got)
	}
	if got := linkServer("http://localhost:8080\nconnected"); got != "unknown server" {
		t.Fatalf("break: %q", got)
	}
	if got := linkServer("  "); got != "unknown server" {
		t.Fatalf("empty: %q", got)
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
	if !peerHitOK(files.FileMeta{Name: "a.mp3", Size: 1}, "a", "audio") {
		t.Fatal("audio hit should pass")
	}
	if peerHitOK(files.FileMeta{Name: "a.mp3", Size: 1}, "a", "image") {
		t.Fatal("audio hit should not pass an image filter")
	}
}

// TestSearchKeepsALargeSharedFile checks that a large shared file still
// appears when another member offers it.
func TestSearchKeepsALargeSharedFile(t *testing.T) {
	iso := files.FileMeta{Name: "Fedora.iso", Size: 2 << 30}
	if !peerHitOK(iso, "iso", "") {
		t.Fatal("a large shared ISO should stay searchable")
	}
	if !peerHitOK(iso, "fedora", "") {
		t.Fatal("the ISO name should match the query")
	}
}

// TestSearchDropsSensitiveNames checks that credential-like names and paths
// stay out of local results and of offers from other members.
func TestSearchDropsSensitiveNames(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.fileIdx["docs/readme.txt"] = files.FileMeta{Name: "docs/readme.txt", Size: 1, Path: "/tmp/docs/readme.txt"}
	c.fileIdx["docs/tokens.json"] = files.FileMeta{Name: "docs/tokens.json", Size: 1, Path: "/tmp/docs/tokens.json"}
	c.fileIdx["docs/secretary.txt"] = files.FileMeta{Name: "docs/secretary.txt", Size: 1}
	c.fileIdx["notes.txt"] = files.FileMeta{Name: "notes.txt", Size: 1, Path: "/tmp/secrets/notes.txt"}
	got := c.searchLocal("txt", "")
	names := map[string]bool{}
	for _, m := range got {
		names[m.Name] = true
	}
	if !names["docs/readme.txt"] || !names["docs/secretary.txt"] || names["notes.txt"] || len(got) != 2 {
		t.Fatalf("hits %+v", got)
	}
	if len(c.searchLocal("token", "")) != 0 {
		t.Fatal("tokens.json should not be returned")
	}
	if peerHitOK(files.FileMeta{Name: "api/tokens.json", Size: 1}, "token", "") {
		t.Fatal("a sensitive name should not be offered")
	}
	if !peerHitOK(files.FileMeta{Name: "secretary.txt", Size: 1}, "secret", "") {
		t.Fatal("secretary should stay searchable")
	}
}

// TestReindexDropsSensitiveNames checks that an incremental pass removes a
// sensitive file already in the index and does not hash a sensitive directory.
func TestReindexDropsSensitiveNames(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tokens.txt"), []byte("b"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "secrets"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets", "note.txt"), []byte("c"), 0600); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.config.SharedDirs = []SharedDir{{Path: dir}}
	c.fileIdx["keep.txt"] = files.FileMeta{Name: "keep.txt", Path: filepath.Join(dir, "keep.txt")}
	c.fileIdx["tokens.txt"] = files.FileMeta{Name: "tokens.txt", Path: filepath.Join(dir, "tokens.txt")}
	c.fileIdx["secrets/note.txt"] = files.FileMeta{Name: "secrets/note.txt", Path: filepath.Join(dir, "secrets", "note.txt")}
	c.mu.Unlock()
	c.reindexIncremental()
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, ok := c.fileIdx["keep.txt"]; !ok || len(c.fileIdx) != 1 {
		t.Fatalf("index %+v", c.fileIdx)
	}
}

// TestLoadIndexDropsSensitiveNames checks that a cache from before the filter
// is rewritten without the sensitive rows and asks startup to rebuild instead
// of treating the remaining partial cache as complete.
func TestLoadIndexDropsSensitiveNames(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	keepPath := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(keepPath, []byte("k"), 0600); err != nil {
		t.Fatal(err)
	}
	keepInfo, err := os.Stat(keepPath)
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: dir}}
	raw := map[string]files.FileMeta{
		"keep.txt":   {Name: "keep.txt", Path: keepPath, Size: keepInfo.Size(), Mtime: keepInfo.ModTime().Unix()},
		"tokens.txt": {Name: "tokens.txt", Path: filepath.Join(dir, "tokens.txt")},
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	path := statePath("f2f-index.json")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if !c.loadIndex() {
		t.Fatal("a cache with a dropped sensitive row should stay loaded")
	}
	c.mu.RLock()
	_, kept := c.fileIdx["keep.txt"]
	_, dropped := c.fileIdx["tokens.txt"]
	incomplete := c.indexIncomplete
	c.mu.RUnlock()
	if !kept || dropped || !incomplete {
		t.Fatalf("index %+v incomplete=%v", c.fileIdx, incomplete)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "tokens") {
		t.Fatal("sensitive name still in the cache")
	}
}

// TestHandleGetRefusesSensitiveName checks that a leftover index row is not sent.
func TestHandleGetRefusesSensitiveName(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.fileIdx["tokens.txt"] = files.FileMeta{Name: "tokens.txt", Path: "/tmp/tokens.txt", Size: 4}
	payload, err := json.Marshal(files.GetReq{Name: "tokens.txt"})
	if err != nil {
		t.Fatal(err)
	}
	c.handleGet("peer0123", "community", payload)
	if len(c.uploads) != 0 {
		t.Fatalf("upload started: %+v", c.uploads)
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
