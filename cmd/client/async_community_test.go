package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	clientapi "f2f/internal/client"
	"f2f/internal/protocol"
)

// newLateCommunityClient builds a joined community with a server that a test
// can pause, so a response can finish after the community has been left.
func newLateCommunityClient(t *testing.T, serverURL string) (*Client, CommunityConfig) {
	t.Helper()
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.indexPaused.Store(true)
	comm := CommunityConfig{
		Name:   "famille",
		Secret: "secret-famille",
		ID:     protocol.CommunityID("famille", "secret-famille"),
	}
	c.mu.Lock()
	c.config.ServerURL = serverURL
	c.config.Communities = []CommunityConfig{comm}
	c.mu.Unlock()
	return c, comm
}

// waitForTestSignal bounds a test's asynchronous synchronization point.
func waitForTestSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// TestLateModeratorRefreshDoesNotReplaceRoles checks that a role response from
// an older configuration cannot restore moderator state after leave.
func TestLateModeratorRefreshDoesNotReplaceRoles(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/role" {
			http.NotFound(w, r)
			return
		}
		started <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"role": "creator"})
	}))
	defer srv.Close()
	c, comm := newLateCommunityClient(t, srv.URL)

	done := make(chan struct{})
	go func() {
		c.refreshModerator()
		close(done)
	}()
	waitForTestSignal(t, started, "role request")
	c.forgetCommunity(comm.ID, comm.Name)
	close(release)
	waitForTestSignal(t, done, "moderator refresh")

	c.mu.RLock()
	role := c.creatorOf[comm.ID]
	moderator := c.moderator
	c.mu.RUnlock()
	if role || moderator {
		t.Fatalf("late role response restored moderator state: role=%v moderator=%v", role, moderator)
	}
}

// TestLateModPolicyResponseDoesNotResurrectLeftCommunity checks the write
// handler's post-response configuration check, not just the read refresh.
func TestLateModPolicyResponseDoesNotResurrectLeftCommunity(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, comm := newLateCommunityClient(t, srv.URL)
	c.mu.Lock()
	c.creatorOf[comm.ID] = true
	c.mu.Unlock()

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id":"`+comm.ID+`","level":"off","prompt":""}`))
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		c.handleModPolicy(rec, req)
		close(done)
	}()
	waitForTestSignal(t, started, "policy request")
	c.forgetCommunity(comm.ID, comm.Name)
	close(release)
	waitForTestSignal(t, done, "policy handler")

	c.mu.RLock()
	_, policyPresent := c.modPolicy[comm.ID]
	role := c.creatorOf[comm.ID]
	c.mu.RUnlock()
	if policyPresent || role {
		t.Fatalf("late policy response restored state: policy=%v role=%v", policyPresent, role)
	}
}

// TestLateHookResponseDoesNotStoreToken checks that an enable response arriving
// after leave cannot put a workflow secret back into the configuration.
func TestLateHookResponseDoesNotStoreToken(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"enabled": true,
			"token":   strings.Repeat("ab", 32),
		})
	}))
	defer srv.Close()
	c, comm := newLateCommunityClient(t, srv.URL)
	c.mu.Lock()
	c.creatorOf[comm.ID] = true
	c.mu.Unlock()

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id":"`+comm.ID+`","action":"on"}`))
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		c.handleHook(rec, req)
		close(done)
	}()
	waitForTestSignal(t, started, "hook request")
	c.forgetCommunity(comm.ID, comm.Name)
	close(release)
	waitForTestSignal(t, done, "hook handler")

	c.mu.RLock()
	token := c.config.HookTokens[comm.ID]
	enabled := c.hookOn[comm.ID]
	role := c.creatorOf[comm.ID]
	c.mu.RUnlock()
	if token != "" || enabled || role {
		t.Fatalf("late hook response restored state: token=%q enabled=%v role=%v", token, enabled, role)
	}
}

// TestLatePresenceDoesNotResurrectLeftCommunity checks that a presence reply
// from an old configuration cannot recreate wall or signal hints after rejoin.
func TestLatePresenceDoesNotResurrectLeftCommunity(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/presence" {
			http.NotFound(w, r)
			return
		}
		started <- struct{}{}
		<-release
		w.Header().Set("X-F2f-Wall-Rev", "7")
		w.Header().Set("X-F2f-Signal", "1")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, comm := newLateCommunityClient(t, srv.URL)

	done := make(chan struct{})
	go func() {
		c.sendPresence(true)
		close(done)
	}()
	waitForTestSignal(t, started, "presence request")
	c.forgetCommunity(comm.ID, comm.Name)
	if err := c.storeCommunity(comm.Name, comm.Secret, comm.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitForTestSignal(t, done, "presence refresh")

	c.mu.RLock()
	_, announced := c.wallAnnounced[comm.ID]
	_, waiting := c.signalWait[comm.ID]
	sawWall := c.sawWallRev
	sawSignal := c.sawSignalHint
	c.mu.RUnlock()
	if announced || waiting || sawWall || sawSignal {
		t.Fatalf("late presence restored community hints: announced=%v waiting=%v sawWall=%v sawSignal=%v", announced, waiting, sawWall, sawSignal)
	}
}

// TestLateBotResponseDoesNotResurrectLeftCommunity checks that a model reply
// finishing after leave/rejoin cannot append a bot exchange to the new room.
func TestLateBotResponseDoesNotResurrectLeftCommunity(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/bot" {
			http.NotFound(w, r)
			return
		}
		started <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"reply": "late reply"})
	}))
	defer srv.Close()
	c, comm := newLateCommunityClient(t, srv.URL)

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"community":"`+comm.ID+`","message":"hello"}`))
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		c.handleBotUI(rec, req)
		close(done)
	}()
	waitForTestSignal(t, started, "bot request")
	c.forgetCommunity(comm.ID, comm.Name)
	if err := c.storeCommunity(comm.Name, comm.Secret, comm.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitForTestSignal(t, done, "bot response")

	c.mu.RLock()
	messages := append([]ChatMsg(nil), c.pm["bot"]...)
	c.mu.RUnlock()
	for _, message := range messages {
		if message.CommunityID == comm.ID {
			t.Fatalf("late bot response restored a community exchange: %+v", message)
		}
	}
}

// TestChatQueueRejectsOldGenerationAfterRejoin checks the configuration guard
// at the outbox mutation itself, before a message can be persisted or echoed.
func TestChatQueueRejectsOldGenerationAfterRejoin(t *testing.T) {
	c, comm := newLateCommunityClient(t, "http://127.0.0.1:1")
	c.mu.RLock()
	oldServer := c.config.ServerURL
	oldGeneration := c.configGeneration
	c.mu.RUnlock()
	c.forgetCommunity(comm.ID, comm.Name)
	if err := c.storeCommunity(comm.Name, comm.Secret, comm.ID); err != nil {
		t.Fatal(err)
	}

	c.mu.Lock()
	id, err := c.queueChatDeliveriesLocked(comm, oldServer, oldGeneration, "CHAT old", []string{strings.Repeat("b", 64)})
	c.mu.Unlock()
	if err == nil || id != "" {
		t.Fatalf("old-generation queue returned id=%q err=%v", id, err)
	}
	c.mu.RLock()
	pending := len(c.chatOutbox)
	c.mu.RUnlock()
	if pending != 0 {
		t.Fatalf("old-generation queue left %d pending deliveries", pending)
	}
}

// TestLateReviewedWallPostDoesNotResurrectLeftCommunity checks that a model
// response from before leave cannot publish into an identical rejoined wall.
func TestLateReviewedWallPostDoesNotResurrectLeftCommunity(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/moderate-text" {
			http.NotFound(w, r)
			return
		}
		started <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"action": "allow"})
	}))
	defer srv.Close()
	c, comm := newLateCommunityClient(t, srv.URL)
	c.ollamaOn = true

	var postErr error
	done := make(chan struct{})
	go func() {
		_, postErr = c.postReviewedWall(comm.ID, "message ancien")
		close(done)
	}()
	waitForTestSignal(t, started, "wall review request")
	c.forgetCommunity(comm.ID, comm.Name)
	if err := c.storeCommunity(comm.Name, comm.Secret, comm.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitForTestSignal(t, done, "reviewed wall post")
	if postErr == nil {
		t.Fatal("stale review response published into the rejoined wall")
	}
	c.mu.RLock()
	messages := len(c.wall[comm.ID])
	c.mu.RUnlock()
	if messages != 0 {
		t.Fatalf("stale review restored %d wall messages", messages)
	}
}

// TestLatePeerEventsForOldGenerationAreIgnoredAfterRejoin checks the exact
// leave/rejoin case where the community text is identical but its generation
// is different.
func TestLatePeerEventsForOldGenerationAreIgnoredAfterRejoin(t *testing.T) {
	c, comm := newLateCommunityClient(t, "http://127.0.0.1:1")
	c.mu.RLock()
	oldServer := c.config.ServerURL
	oldGeneration := c.configGeneration
	c.mu.RUnlock()
	c.forgetCommunity(comm.ID, comm.Name)
	if err := c.storeCommunity(comm.Name, comm.Secret, comm.ID); err != nil {
		t.Fatal(err)
	}

	page := clientapi.PeerEventPage{Events: []clientapi.PeerEvent{{
		PeerID: strings.Repeat("a", 64), Endpoint: "127.0.0.1:1", Online: true,
	}}}
	c.applyPeerEventsForConfig(comm, oldServer, oldGeneration, page)
	c.mu.RLock()
	_, peersPresent := c.peers[comm.ID]
	_, knownPresent := c.knownPeers[comm.ID][page.Events[0].PeerID]
	c.mu.RUnlock()
	if peersPresent || knownPresent {
		t.Fatalf("old-generation event restored state after rejoin: peers=%v known=%v", peersPresent, knownPresent)
	}
}

// TestLateNetworkIndexRefreshDoesNotResurrectCacheAfterRejoin verifies that
// the old server/generation cannot even record a failed refresh after an
// identical community has been rejoined.
func TestLateNetworkIndexRefreshDoesNotResurrectCacheAfterRejoin(t *testing.T) {
	c, comm := newLateCommunityClient(t, "http://127.0.0.1:1")
	c.mu.Lock()
	c.identity = &protocol.PeerIdentity{ID: strings.Repeat("a", 64)}
	c.searchGeneration = 9
	c.searchQuery = "current"
	c.searchKind = "image"
	c.networkIdx = make(map[string][]networkFile)
	c.networkIdxAt = make(map[string]time.Time)
	oldComms := append([]CommunityConfig(nil), c.config.Communities...)
	oldServer := c.config.ServerURL
	oldGeneration := c.configGeneration
	c.mu.Unlock()

	c.forgetCommunity(comm.ID, comm.Name)
	if err := c.storeCommunity(comm.Name, comm.Secret, comm.ID); err != nil {
		t.Fatal(err)
	}
	c.refreshNetworkIndexesForConfig("current", "image", 9, oldComms, oldServer, oldGeneration)

	c.mu.RLock()
	indexed := len(c.networkIdx)
	refreshNotes := len(c.networkIdxAt)
	c.mu.RUnlock()
	if indexed != 0 || refreshNotes != 0 {
		t.Fatalf("old refresh changed cache after rejoin: indexed=%d notes=%d", indexed, refreshNotes)
	}
}
