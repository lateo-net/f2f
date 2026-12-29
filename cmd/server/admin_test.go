//go:build linux

package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
)

// adminRequestForTest sends one authenticated request to the local admin handler.
func adminRequestForTest(t *testing.T, h *adminHandler, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/admin", strings.NewReader(body))
	req.Header.Set("X-F2F-Admin-Token", token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestAdminAuthenticationAndList checks token authentication and community listing.
func TestAdminAuthenticationAndList(t *testing.T) {
	s, cid, _, _, _ := newCommunityItemFixture(t)
	h := &adminHandler{server: s, token: "secret-token"}
	rec := adminRequestForTest(t, h, "wrong", `{"command":"ls"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token status = %d", rec.Code)
	}
	rec = adminRequestForTest(t, h, "secret-token", `{"command":"ls"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("ls status = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Communities []storage.CommunityInfo `json:"communities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Communities) != 1 || body.Communities[0].ID != cid {
		t.Fatalf("ls body = %+v", body)
	}
}

// TestAdminPeersAndRemoveSafety checks peer counts and the confirmation and
// force requirements for deleting an active community.
func TestAdminPeersAndRemoveSafety(t *testing.T) {
	s, cid, _, _, _ := newCommunityItemFixture(t)
	h := &adminHandler{server: s, token: "secret-token"}
	rec := adminRequestForTest(t, h, "secret-token", `{"command":"ps"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("ps status = %d", rec.Code)
	}
	var peers struct {
		Communities []adminPeerRow `json:"communities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &peers); err != nil {
		t.Fatal(err)
	}
	if len(peers.Communities) != 1 || peers.Communities[0].ID != cid || peers.Communities[0].Members < 1 {
		t.Fatalf("ps body = %+v", peers)
	}

	rec = adminRequestForTest(t, h, "secret-token", `{"command":"rm","id":"`+cid+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("rm without confirmation = %d", rec.Code)
	}
	rec = adminRequestForTest(t, h, "secret-token", `{"command":"rm","id":"`+cid+`","yes":true}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("rm active without force = %d %s", rec.Code, rec.Body.String())
	}
	rec = adminRequestForTest(t, h, "secret-token", `{"command":"rm","id":"`+cid+`","yes":true,"force":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("rm forced = %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := s.communities[cid]; ok {
		t.Fatal("community remains in memory after rm")
	}
	if _, _, err := s.store.GetCommunity(cid); !errors.Is(err, storage.ErrCommunityNotFound) {
		t.Fatalf("community remains in DB: %v", err)
	}
}

// TestAdminRemoveKeepsOtherCommunities checks that removing one active
// community leaves the other community and its members available.
func TestAdminRemoveKeepsOtherCommunities(t *testing.T) {
	s, cid, _, _, other := newCommunityItemFixture(t)
	otherCID := strings.Repeat("f", 64)
	key := testCommunityKey(otherCID)
	if err := s.store.CreateCommunity(otherCID, "", base64.StdEncoding.EncodeToString(key.PublicKey)); err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, otherCID, other)
	h := &adminHandler{server: s, token: "secret-token"}

	// The active target must still require the explicit force confirmation.
	rec := adminRequestForTest(t, h, "secret-token", `{"command":"rm","id":"`+cid+`","yes":true}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("rm active without force = %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := s.communities[cid]; !ok {
		t.Fatal("rejected rm removed the target community")
	}
	if _, ok := s.communities[otherCID]; !ok {
		t.Fatal("rejected rm removed the other community")
	}

	rec = adminRequestForTest(t, h, "secret-token", `{"command":"rm","id":"`+cid+`","yes":true,"force":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("rm forced = %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := s.communities[cid]; ok {
		t.Fatal("target community remains in memory after rm")
	}
	remaining := s.communities[otherCID]
	if remaining == nil {
		t.Fatal("other community was removed with the target")
	}
	if _, _, err := s.store.GetCommunity(otherCID); err != nil {
		t.Fatalf("other community was deleted from the database: %v", err)
	}
	remaining.mu.RLock()
	_, memberStillPresent := remaining.peers[other.ID]
	remaining.mu.RUnlock()
	if !memberStillPresent {
		t.Fatal("other community lost its member during rm")
	}
}

// TestAdminStopAndReloadArguments checks stop/reload dispatch and reload argument
// validation without starting a replacement process.
func TestAdminStopAndReloadArguments(t *testing.T) {
	called := make(chan struct{}, 1)
	h := &adminHandler{server: &Server{}, token: "secret-token", shutdown: func() { called <- struct{}{} }}
	for _, command := range []string{"stop", "reload"} {
		rec := adminRequestForTest(t, h, "secret-token", `{"command":"`+command+`"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", command, rec.Code)
		}
		select {
		case <-called:
		case <-time.After(time.Second):
			t.Fatalf("%s did not request shutdown", command)
		}
	}

	args, err := serverArgsWithoutReload([]string{"-config", "server.json", "reload"})
	if err != nil || len(args) != 2 || args[0] != "-config" || args[1] != "server.json" {
		t.Fatalf("reload args = %+v, %v", args, err)
	}
	if _, err := serverArgsWithoutReload([]string{"reload", "-config", "server.json"}); err == nil {
		t.Fatal("flags after reload were accepted")
	}
	if _, err := serverArgsWithoutReload([]string{"reload", "reload"}); err == nil {
		t.Fatal("duplicate reload was accepted")
	}
}

// TestParseRmArgs checks the required confirmation and accepted rm options.
func TestParseRmArgs(t *testing.T) {
	id, yes, force, err := parseRmArgs([]string{"abc", "--yes", "--force"})
	if err != nil || id != "abc" || !yes || !force {
		t.Fatalf("parseRmArgs = %q %v %v %v", id, yes, force, err)
	}
	if _, _, _, err := parseRmArgs([]string{"abc"}); err == nil {
		t.Fatal("rm without --yes was accepted")
	}
	if _, _, _, err := parseRmArgs([]string{"abc", "--unknown"}); err == nil {
		t.Fatal("unknown rm option was accepted")
	}
}

// TestAdminRequestsUseJSON checks bounded plain-text errors for unknown commands.
func TestAdminRequestsUseJSON(t *testing.T) {
	h := &adminHandler{server: &Server{}, token: "secret-token"}
	req := httptest.NewRequest(http.MethodPost, "/admin", strings.NewReader(`{"command":"unknown"}`))
	req.Header.Set("X-F2F-Admin-Token", "secret-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown command status = %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatal("error response should remain plain text")
	}
}

// TestReloadMarkerLifecycle checks duplicate-marker rejection and recreation.
func TestReloadMarkerLifecycle(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "f2f.db")
	if err := createReloadMarker(dbPath); err != nil {
		t.Fatal(err)
	}
	if err := createReloadMarker(dbPath); err == nil {
		t.Fatal("duplicate reload marker was accepted")
	}
	if err := os.Remove(reloadMarkerPath(dbPath)); err != nil {
		t.Fatal(err)
	}
	if err := createReloadMarker(dbPath); err != nil {
		t.Fatalf("marker could not be recreated: %v", err)
	}
}

// TestAdminProtocolIDValidation checks the community identifier accepted by
// the admin protocol boundary.
func TestAdminProtocolIDValidation(t *testing.T) {
	if !protocol.ValidCommunityID(strings.Repeat("a", 64)) {
		t.Fatal("valid community ID rejected")
	}
}
