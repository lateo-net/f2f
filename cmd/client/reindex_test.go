package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"f2f/internal/files"
	"f2f/internal/protocol"
)

// TestReindexHandlerChecksConfirmationAndState verifies that the local endpoint
// refuses unconfirmed, paused, empty, and already-requested full scans.
func TestReindexHandlerChecksConfirmationAndState(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	c.config.SharedDirs = []SharedDir{{Path: root}}

	request := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/reindex", strings.NewReader(body))
		rec := httptest.NewRecorder()
		c.handleReindex(rec, req)
		return rec
	}
	if rec := request(`{}`); rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != "confirm" {
		t.Fatalf("unconfirmed request = %d %q", rec.Code, rec.Body.String())
	}

	c.indexPaused.Store(true)
	if rec := request(`{"confirm":true}`); rec.Code != http.StatusConflict || strings.TrimSpace(rec.Body.String()) != "paused" {
		t.Fatalf("paused request = %d %q", rec.Code, rec.Body.String())
	}
	c.indexPaused.Store(false)

	c.config.SharedDirs = nil
	if rec := request(`{"confirm":true}`); rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != "no-shares" {
		t.Fatalf("empty request = %d %q", rec.Code, rec.Body.String())
	}

	c.config.SharedDirs = []SharedDir{{Path: root}}
	c.indexFullPending.Store(true)
	if rec := request(`{"confirm":true}`); rec.Code != http.StatusConflict || strings.TrimSpace(rec.Body.String()) != "busy" {
		t.Fatalf("duplicate request = %d %q", rec.Code, rec.Body.String())
	}
	c.indexFullPending.Store(false)
}

// TestReindexHandlerAcceptsAConfirmedPass checks that a valid request starts
// the asynchronous full scan instead of running it in the HTTP handler.
func TestReindexHandlerAcceptsAConfirmedPass(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: root}}
	req := httptest.NewRequest(http.MethodPost, "/reindex", strings.NewReader(`{"confirm":true}`))
	rec := httptest.NewRecorder()
	c.handleReindex(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("accepted request status = %d, body = %q", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.RLock()
		pending := c.indexFullPending.Load()
		count := len(c.fileIdx)
		c.mu.RUnlock()
		if !pending && count == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("confirmed full reindex did not finish")
}

// TestFullReindexForcesPublicationOfAnUnchangedIndex checks that a complete
// rebuild publishes even when the previous fingerprint is already known.
func TestFullReindexForcesPublicationOfAnUnchangedIndex(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: root}}
	c.config.Communities = []CommunityConfig{{ID: protocol.CommunityID("amis", "s"), Name: "amis", Secret: "s"}}
	posted := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/index" && r.Method == http.MethodPost {
			posted <- struct{}{}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c.config.ServerURL = srv.URL

	c.reindex()
	c.mu.RLock()
	meta := c.fileIdx["a.txt"]
	c.mu.RUnlock()
	list := metasForCommunity([]files.FileMeta{meta}, c.config.Communities[0], c.config.Communities)
	c.markIndexPushed(c.config.Communities[0].ID, indexFingerprint(list))

	c.reindexAndPublish()
	select {
	case <-posted:
	case <-time.After(3 * time.Second):
		t.Fatal("unchanged index was not published after a full reindex")
	}
}

// TestFullReindexWithoutSharesDoesNotPublish checks that an empty local
// configuration cannot turn into an empty publication on the server.
func TestFullReindexWithoutSharesDoesNotPublish(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{{ID: protocol.CommunityID("amis", "s"), Name: "amis", Secret: "s"}}
	posted := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/index" && r.Method == http.MethodPost {
			posted <- struct{}{}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c.config.ServerURL = srv.URL

	c.reindexAndPublish()
	select {
	case <-posted:
		t.Fatal("full reindex without shares published an empty index")
	case <-time.After(250 * time.Millisecond):
	}
}

// TestFailedFullReindexDoesNotPublish checks that a failed rebuild marks the
// snapshot incomplete and leaves the previously published index untouched.
func TestFailedFullReindexDoesNotPublish(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: root}}
	c.config.Communities = []CommunityConfig{{ID: protocol.CommunityID("amis", "s"), Name: "amis", Secret: "s"}}
	c.reindex()
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	posted := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/index" && r.Method == http.MethodPost {
			posted <- struct{}{}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c.config.ServerURL = srv.URL

	c.reindexAndPublish()
	c.mu.RLock()
	incomplete := c.indexIncomplete
	c.mu.RUnlock()
	if !incomplete {
		t.Fatal("failed full reindex was marked complete")
	}
	select {
	case <-posted:
		t.Fatal("failed full reindex published a partial snapshot")
	case <-time.After(250 * time.Millisecond):
	}
}
