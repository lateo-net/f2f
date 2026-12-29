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

	clientapi "f2f/internal/client"
)

// TestForgetCommunityDropsRestrictedShare checks that leaving removes the
// community, its wall, and shares limited to it, and keeps the rest.
func TestForgetCommunityDropsRestrictedShare(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("F2F_CLIENT_DIR", dir)
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{
		{Name: "famille", ID: "id-famille", Secret: "secret-famille"},
		{Name: "travail", ID: "id-travail", Secret: "secret-travail"},
	}
	c.config.SharedDirs = []SharedDir{
		{Path: filepath.Join(dir, "photos"), Community: "famille"},
		{Path: filepath.Join(dir, "tous"), Community: ""},
	}
	c.peers["id-famille"] = []PeerView{{PeerID: "aaaaaaaaaaaaaaaa"}}
	c.knownPeers["id-famille"] = map[string]KnownPeer{
		"aaaaaaaaaaaaaaaa": {PeerID: "aaaaaaaaaaaaaaaa", Endpoint: "127.0.0.1:40000"},
	}
	c.peerListOK["id-famille"] = true
	c.dialRetryAt["id-famille|aaaaaaaaaaaaaaaa"] = time.Now().Add(time.Hour)
	c.directClosedAt["id-famille|aaaaaaaaaaaaaaaa"] = time.Now()
	c.wall["id-famille"] = []ChatMsg{{Text: "bonjour"}}
	c.chat["id-famille"] = []ChatMsg{{Text: "salon"}}
	c.creatorOf["id-famille"] = true
	c.modPolicy = map[string]communityPolicy{
		"id-famille": {Level: "on", Prompt: "ancienne règle"},
	}
	c.moderator = true
	c.moderator = true
	c.mu.Unlock()
	if err := os.MkdirAll(statePath("walls"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.wallPath("id-famille"), []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}

	c.forgetCommunity("id-famille", "famille")

	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.config.Communities) != 1 || c.config.Communities[0].Name != "travail" {
		t.Fatalf("communities: %+v", c.config.Communities)
	}
	if len(c.config.SharedDirs) != 1 || c.config.SharedDirs[0].Community != "" {
		t.Fatalf("shares: %+v", c.config.SharedDirs)
	}
	if _, ok := c.peers["id-famille"]; ok {
		t.Fatal("peer list of the left community should be dropped")
	}
	if _, ok := c.knownPeers["id-famille"]; ok {
		t.Fatal("known endpoint hints of the left community should be dropped")
	}
	if _, ok := c.peerListOK["id-famille"]; ok {
		t.Fatal("fresh-admission flag of the left community should be dropped")
	}
	for key := range c.dialRetryAt {
		if strings.HasPrefix(key, "id-famille|") {
			t.Fatal("retry state of the left community should be dropped")
		}
	}
	for key := range c.directClosedAt {
		if strings.HasPrefix(key, "id-famille|") {
			t.Fatal("close state of the left community should be dropped")
		}
	}
	if _, ok := c.wall["id-famille"]; ok {
		t.Fatal("local wall should be dropped")
	}
	if c.creatorOf["id-famille"] || c.moderator {
		t.Fatal("creator flag should be cleared")
	}
	if _, ok := c.modPolicy["id-famille"]; ok {
		t.Fatal("moderator policy of the left community should be dropped")
	}
	if _, err := os.Stat(c.wallPath("id-famille")); !os.IsNotExist(err) {
		t.Fatalf("wall file should be removed, err=%v", err)
	}
}

// TestLeaveForgetsACommunityTheServerDoesNotKnow checks that a server change
// can drop a community the new server never approved. Another refusal keeps it.
func TestLeaveForgetsACommunityTheServerDoesNotKnow(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("F2F_CLIENT_DIR", dir)
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{
		{Name: "famille", ID: "id-famille", Secret: "secret-famille"},
	}
	c.mu.Unlock()

	missing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "community not found", http.StatusBadRequest)
	}))
	defer missing.Close()
	c.mu.Lock()
	c.config.ServerURL = missing.URL
	c.mu.Unlock()
	if err := c.leaveCommunity("id-famille"); err != nil {
		t.Fatal(err)
	}
	c.mu.RLock()
	left := len(c.config.Communities)
	c.mu.RUnlock()
	if left != 0 {
		t.Fatalf("community should be forgotten, still %d", left)
	}

	c.mu.Lock()
	c.config.Communities = []CommunityConfig{
		{Name: "famille", ID: "id-famille", Secret: "secret-famille"},
	}
	c.mu.Unlock()
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "too many failures", http.StatusTooManyRequests)
	}))
	defer busy.Close()
	c.mu.Lock()
	c.config.ServerURL = busy.URL
	c.mu.Unlock()
	if err := c.leaveCommunity("id-famille"); err == nil {
		t.Fatal("a lockout must not drop the community")
	}
	c.mu.RLock()
	left = len(c.config.Communities)
	c.mu.RUnlock()
	if left != 1 {
		t.Fatalf("community should stay during lockout, got %d", left)
	}
}

// TestWallFileSurvivesRestart checks that a wall written by this client is reloaded
// by the next process from the same data directory.
func TestWallFileSurvivesRestart(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{{ID: "id-famille", Name: "famille", Secret: "secret-famille"}}
	c.mu.Lock()
	c.wall["id-famille"] = []ChatMsg{{From: "aaaaaaaaaaaaaaaa", Text: "bonjour", TS: 10}}
	c.mu.Unlock()
	c.saveWall("id-famille")

	again, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	again.config.Communities = []CommunityConfig{{ID: "id-famille", Name: "famille", Secret: "secret-famille"}}
	again.loadWalls()
	again.mu.RLock()
	defer again.mu.RUnlock()
	msgs := again.wall["id-famille"]
	if len(msgs) != 1 || msgs[0].Text != "bonjour" {
		t.Fatalf("wall = %+v", msgs)
	}
}

// TestClaimTargetRejectsAnotherName checks that /claim with a foreign name
// is recognized, and that a bare /claim stays bound to the open community.
func TestClaimTargetRejectsAnotherName(t *testing.T) {
	if name, ok := claimTarget("/claim"); !ok || name != "" {
		t.Fatalf("bare claim: %q %v", name, ok)
	}
	name, ok := claimTarget("/claim Famille")
	if !ok || name != "Famille" {
		t.Fatalf("named claim: %q %v", name, ok)
	}
	if _, ok := claimTarget("/help"); ok {
		t.Fatal("/help is not a claim")
	}
}

// TestLatePeerEventsDoNotResurrectLeftCommunity checks that a long-poll reply
// finishing after leave cannot recreate the departed community's peer list.
func TestLatePeerEventsDoNotResurrectLeftCommunity(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.indexPaused.Store(true)
	const (
		leftID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		peer   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	)
	c.config.Communities = []CommunityConfig{{ID: leftID, Name: "famille", Secret: "secret-famille"}}
	c.forgetCommunity(leftID, "famille")

	c.applyPeerEvents(leftID, clientapi.PeerEventPage{Events: []clientapi.PeerEvent{{
		PeerID: peer, Endpoint: "127.0.0.1:1", Online: true,
	}}})

	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, present := c.peers[leftID]; present {
		t.Fatal("late peer event restored the departed community")
	}
	if _, present := c.knownPeers[leftID][peer]; present {
		t.Fatal("late peer event restored a known endpoint")
	}
}

// TestLatePeerRefreshDoesNotResurrectLeftCommunity checks the full HTTP refresh
// path, not just the event-fold helper.
func TestLatePeerRefreshDoesNotResurrectLeftCommunity(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.indexPaused.Store(true)
	const (
		leftID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		peer   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(clientapi.PeersResponse{Peers: []clientapi.PeerInfo{{
			PeerID: peer, Endpoint: "127.0.0.1:1",
		}}})
	}))
	defer srv.Close()
	c.config.ServerURL = srv.URL
	c.config.Communities = []CommunityConfig{{ID: leftID, Name: "famille", Secret: "secret-famille"}}
	done := make(chan struct{})
	go func() {
		c.refreshPeers()
		close(done)
	}()
	<-started
	c.forgetCommunity(leftID, "famille")
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("peer refresh did not finish")
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, present := c.peers[leftID]; present {
		t.Fatal("late peer refresh restored the departed community")
	}
}
