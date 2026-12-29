//go:build linux

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"f2f/internal/protocol"
)

// TestCommunityItemsConfigDefaultJSONAndEnvironment checks that community
// items default on and that JSON and environment overrides are validated.
func TestCommunityItemsConfigDefaultJSONAndEnvironment(t *testing.T) {
	cfg := loadConfig("")
	if !cfg.CommunityItems {
		t.Fatal("community items must be enabled by default")
	}

	path := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(path, []byte(`{"community_items":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg = loadConfig(path)
	if cfg.CommunityItems {
		t.Fatal("JSON false did not disable community items")
	}

	t.Setenv("F2F_COMMUNITY_ITEMS", "true")
	cfg.CommunityItems = false
	if err := applyCommunityItemsEnv(&cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.CommunityItems {
		t.Fatal("environment true did not enable community items")
	}
	t.Setenv("F2F_COMMUNITY_ITEMS", "not-a-boolean")
	if err := applyCommunityItemsEnv(&cfg); err == nil {
		t.Fatal("invalid environment value was accepted")
	}
}

// TestCommunityItemsDisabledInfoAndPresence checks that disabled mode is
// advertised and suppresses active-count presence headers.
func TestCommunityItemsDisabledInfoAndPresence(t *testing.T) {
	s, cid := wallChainFixture(t)
	s.communityItemsDisabled = true
	rec := httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if enabled, ok := info["community_items"].(bool); !ok || enabled {
		t.Fatalf("info community_items = %+v", info["community_items"])
	}

	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	rec = postPresence(s, cid, id, "", true)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("presence: %d", rec.Code)
	}
	if got := rec.Header().Get(protocol.PollsCountHeader); got != "" {
		t.Fatalf("poll count header published while disabled: %q", got)
	}
	if got := rec.Header().Get(protocol.IdeasCountHeader); got != "" {
		t.Fatalf("idea count header published while disabled: %q", got)
	}
}
