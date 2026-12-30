package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"f2f/internal/invite"
	"f2f/internal/protocol"
)

// TestStoreImportedCommunityRejectsChangedGeneration verifies that a late
// invitation cannot overwrite a configuration changed while it was joining.
func TestStoreImportedCommunityRejectsChangedGeneration(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const oldServer = "http://old-server.invalid"
	c.config.ServerURL = oldServer
	c.configGeneration = 12
	const name = "late-invitation"
	const secret = "late-invitation-secret-with-24-characters"
	cid := protocol.CommunityID(name, secret)
	if err := c.storeCommunityConfigForGeneration(name, secret, cid, "http://new-server.invalid", 11); err == nil {
		t.Fatal("stale import was accepted")
	}
	if c.config.ServerURL != oldServer || len(c.config.Communities) != 0 || c.configGeneration != 12 {
		t.Fatalf("stale import changed configuration: server=%q communities=%+v generation=%d", c.config.ServerURL, c.config.Communities, c.configGeneration)
	}
}

// TestImportInviteUsesInvitationServer verifies that importing an invitation
// does not create or join the community on the previously configured server.
func TestImportInviteUsesInvitationServer(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.ListenAddr = "127.0.0.1:12345"

	var oldRequests atomic.Int32
	oldServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		oldRequests.Add(1)
		http.Error(w, "wrong server", http.StatusInternalServerError)
	}))
	defer oldServer.Close()

	var presenceRequests atomic.Int32
	inviteServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/community/challenge":
			// A forbidden creation makes addCommunityOnServer take its join
			// path without requiring a real proof-of-work computation.
			http.Error(w, "creation forbidden", http.StatusForbidden)
		case "/v1/presence":
			presenceRequests.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected request", http.StatusNotFound)
		}
	}))
	defer inviteServer.Close()
	c.config.ServerURL = oldServer.URL
	c.themeGeneration = 3
	c.themeServer = oldServer.URL
	c.themeRev = "old-revision"
	c.themeRevWanted = "old-revision"
	c.sawThemeRev = true
	c.themeRevBusy = true

	const name = "invitation-test"
	const secret = "invitation-test-secret-with-24-characters"
	inv := invite.New(name, secret, inviteServer.URL, "")
	body, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/import-invite", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	c.handleImportInvite(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("import status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := oldRequests.Load(); got != 0 {
		t.Fatalf("old server received %d requests", got)
	}
	if got := presenceRequests.Load(); got != 1 {
		t.Fatalf("invitation server presence requests = %d", got)
	}
	if c.config.ServerURL != inviteServer.URL {
		t.Fatalf("configured server = %q, want %q", c.config.ServerURL, inviteServer.URL)
	}
	cid := protocol.CommunityID(name, secret)
	if _, ok := c.communityByID(cid); !ok {
		t.Fatalf("imported community %s is not stored", cid)
	}
	if c.themeGeneration != 4 || c.themeServer != "" || c.themeRev != "" || c.themeRevWanted != "" || c.sawThemeRev || c.themeRevBusy {
		t.Fatalf("server change did not reset theme state: generation=%d server=%q rev=%q wanted=%q saw=%v busy=%v", c.themeGeneration, c.themeServer, c.themeRev, c.themeRevWanted, c.sawThemeRev, c.themeRevBusy)
	}
}
