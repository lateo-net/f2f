package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestCommunityItemsDisabledInfoReachesClientState checks that a server which
// disables community items reaches the client and its authenticated UI state.
func TestCommunityItemsDisabledInfoReachesClientState(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/info" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"community_items":false}`))
	}))
	defer server.Close()
	c.config.ServerURL = server.URL

	c.probeServer()
	c.mu.RLock()
	disabled := c.communityItemsDisabled
	c.mu.RUnlock()
	if !disabled {
		t.Fatal("client did not apply community_items:false")
	}

	c.config.UIToken = "tokensecret"
	req := httptest.NewRequest(http.MethodGet, "/state", nil)
	req.Header.Set("X-F2F-Token", "tokensecret")
	rec := httptest.NewRecorder()
	c.handleUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /state: %d %s", rec.Code, rec.Body.String())
	}
	var state struct {
		Enabled bool `json:"community_items_enabled"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Enabled {
		t.Fatal("UI state still advertises community items as enabled")
	}
}

// TestCommunityItemsDisabledSkipsRefreshes checks that a disabled client does
// not call any community-item endpoint, even when communities are configured.
func TestCommunityItemsDisabledSkipsRefreshes(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const community = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "disabled route called", http.StatusNotFound)
	}))
	defer server.Close()
	c.mu.Lock()
	c.communityItemsDisabled = true
	c.config.ServerURL = server.URL
	c.config.Communities = []CommunityConfig{{ID: community, Secret: "secret"}}
	c.mu.Unlock()

	c.refreshAllCommunityItems()
	if calls != 0 {
		t.Fatalf("disabled client made %d community-item requests", calls)
	}
}

// TestCommunityItemsDisabledHidesTabs checks the page rules which hide the two
// tabs, hide their panels and redirect an already selected tab to the Wall.
func TestCommunityItemsDisabledHidesTabs(t *testing.T) {
	for _, needle := range []string{
		`function communityItemsEnabled()`,
		`state.community_items_enabled !== false`,
		`if ((name === 'polls' || name === 'ideas') && !communityItemsEnabled())`,
		`name = 'wall';`,
		`if (!communityItemsEnabled())`,
		`document.getElementById('panel-polls').hidden = true`,
		`document.getElementById('panel-ideas').hidden = true`,
		`btn.hidden = true`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing disabled community-items UI rule %q", needle)
		}
	}
}
