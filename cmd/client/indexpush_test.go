package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"f2f/internal/files"
	"f2f/internal/protocol"
)

// TestIndexPushDueSkipsAKnownCopy checks that a known list is not uploaded again,
// however old the receipt is, and that a new name is.
func TestIndexPushDueSkipsAKnownCopy(t *testing.T) {
	metas := []files.FileMeta{{Name: "b.txt", Size: 2, Hash: "h"}, {Name: "a.txt", Size: 1, Hash: "g"}}
	sum := indexFingerprint(metas)
	if indexFingerprint([]files.FileMeta{metas[1], metas[0]}) != sum {
		t.Fatal("fingerprint should ignore order")
	}
	withPath := indexFingerprint([]files.FileMeta{{Name: "a.txt", Size: 1, Hash: "g", Path: "/tmp/a"}})
	otherPath := indexFingerprint([]files.FileMeta{{Name: "a.txt", Size: 1, Hash: "g", Path: "/other"}})
	if withPath != otherPath {
		t.Fatal("local path should not change the fingerprint")
	}
	if !indexPushDue(indexPushRecord{}, sum) {
		t.Fatal("a first upload should be due")
	}
	if indexPushDue(indexPushRecord{Hash: sum, At: 1}, sum) {
		t.Fatal("a known copy should wait")
	}
	if !indexPushDue(indexPushRecord{Hash: "other", At: time.Now().Unix()}, sum) {
		t.Fatal("a different list should be uploaded")
	}
}

// TestPushIndexesSkipsAnUnchangedCopy checks that a later call skips a known
// list, that process start still uploads that list once, and that a new file is sent.
func TestPushIndexesSkipsAnUnchangedCopy(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/index" && r.Method == http.MethodPost {
			atomic.AddInt32(&hits, 1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c.config.ServerURL = srv.URL
	c.config.Communities = []CommunityConfig{{ID: "cid-1", Name: "amis", Secret: "s"}}
	c.fileIdx["a.txt"] = files.FileMeta{Name: "a.txt", Size: 1, Hash: "ab"}
	sum := indexFingerprint(metasForCommunity([]files.FileMeta{c.fileIdx["a.txt"]}, c.config.Communities[0]))
	c.markIndexPushed("cid-1", sum)
	c.pushIndexes()
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("unchanged index was pushed")
	}
	c.pushIndexesAtStart()
	waitPosts := func(want int32) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for atomic.LoadInt32(&hits) < want && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if atomic.LoadInt32(&hits) != want {
			t.Fatalf("index posts = %d, want %d", atomic.LoadInt32(&hits), want)
		}
	}
	waitPosts(1)
	c.pushIndexes()
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatal("known copy pushed again after startup")
	}
	c.fileIdx["b.txt"] = files.FileMeta{Name: "b.txt", Size: 2, Hash: "cd"}
	c.pushIndexes()
	waitPosts(2)
}

// TestPresenceRefreshPushesAKnownCopyOnce checks that a server ask uploads a
// list that was already accepted, and that a second ask inside the gap does not.
func TestPresenceRefreshPushesAKnownCopyOnce(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	var hits int32
	var ask int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/presence" && atomic.LoadInt32(&ask) == 1 {
			w.Header().Set(protocol.IndexRefreshHeader, "1")
		}
		if r.URL.Path == "/v1/index" && r.Method == http.MethodPost {
			atomic.AddInt32(&hits, 1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c.config.ServerURL = srv.URL
	c.config.Communities = []CommunityConfig{{ID: "cid-1", Name: "amis", Secret: "s"}}
	c.fileIdx["a.txt"] = files.FileMeta{Name: "a.txt", Size: 1, Hash: "ab"}
	sum := indexFingerprint(metasForCommunity([]files.FileMeta{c.fileIdx["a.txt"]}, c.config.Communities[0]))
	c.markIndexPushed("cid-1", sum)
	c.sendPresence(true)
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("presence without an ask uploaded the index")
	}
	atomic.StoreInt32(&ask, 1)
	c.sendPresence(true)
	deadline := time.Now().Add(3 * time.Second)
	for atomic.LoadInt32(&hits) < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("asked index posts = %d", atomic.LoadInt32(&hits))
	}
	c.sendPresence(true)
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatal("a second ask inside the gap uploaded again")
	}
}

// TestIndexRefreshWaitMatchesTheAsk checks that a missing index is answered
// once per eight-hour cycle, and a renewal stays on the shorter pause.
func TestIndexRefreshWaitMatchesTheAsk(t *testing.T) {
	if indexRefreshWait("1") != 8*time.Minute {
		t.Fatalf("renewal %s", indexRefreshWait("1"))
	}
	if indexRefreshWait("2") != 8*time.Hour {
		t.Fatalf("missing %s", indexRefreshWait("2"))
	}
}

// TestStartupSkipsAnIndexTheServerStillHolds checks that a startup upload
// is skipped when presence says the copy is still held and the names match.
func TestStartupSkipsAnIndexTheServerStillHolds(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	var hits int32
	var held int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/presence" && atomic.LoadInt32(&held) == 1 {
			w.Header().Set(protocol.IndexHeldHeader, "1")
		}
		if r.URL.Path == "/v1/index" && r.Method == http.MethodPost {
			atomic.AddInt32(&hits, 1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c.config.ServerURL = srv.URL
	c.config.Communities = []CommunityConfig{{ID: "cid-1", Name: "amis", Secret: "s"}}
	c.fileIdx["a.txt"] = files.FileMeta{Name: "a.txt", Size: 1, Hash: "ab"}
	sum := indexFingerprint(metasForCommunity([]files.FileMeta{c.fileIdx["a.txt"]}, c.config.Communities[0]))
	c.markIndexPushed("cid-1", sum)
	atomic.StoreInt32(&held, 1)
	c.pushIndexesAtStart()
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("held index was uploaded at startup")
	}
	atomic.StoreInt32(&held, 0)
	c.pushIndexesAtStart()
	deadline := time.Now().Add(3 * time.Second)
	for atomic.LoadInt32(&hits) < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("startup posts = %d", atomic.LoadInt32(&hits))
	}
}

// TestStartupSendsAnIndexNewerThanTheHeldCopy checks that a startup upload
// runs when the server still holds an older list. Held means a blob is
// stored, not that the blob matches the index the client has now.
func TestStartupSendsAnIndexNewerThanTheHeldCopy(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/presence" {
			w.Header().Set(protocol.IndexHeldHeader, "1")
		}
		if r.URL.Path == "/v1/index" && r.Method == http.MethodPost {
			atomic.AddInt32(&hits, 1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c.config.ServerURL = srv.URL
	c.config.Communities = []CommunityConfig{{ID: "cid-1", Name: "amis", Secret: "s"}}
	old := files.FileMeta{Name: "a.txt", Size: 1, Hash: "ab"}
	sum := indexFingerprint(metasForCommunity([]files.FileMeta{old}, c.config.Communities[0]))
	c.markIndexPushed("cid-1", sum)
	c.fileIdx["a.txt"] = old
	c.fileIdx["b.txt"] = files.FileMeta{Name: "b.txt", Size: 2, Hash: "cd"}
	c.pushIndexesAtStart()
	deadline := time.Now().Add(3 * time.Second)
	for atomic.LoadInt32(&hits) < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("changed index posts = %d", atomic.LoadInt32(&hits))
	}
}

// TestWallFetchDueOnRevisionOrPending checks that an unchanged wall is not
// downloaded again, and that a new revision or a local post is.
func TestWallFetchDueOnRevisionOrPending(t *testing.T) {
	if wallFetchDue("4", "4", false) {
		t.Fatal("unchanged wall would be downloaded")
	}
	if !wallFetchDue("4", "5", false) || !wallFetchDue("4", "4", true) {
		t.Fatal("a changed wall or a pending post should be downloaded")
	}
}
