package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestFileSharingSwitchReachesTheClient checks that files:false from /v1/info
// reaches the UI state and refuses a local search.
func TestFileSharingSwitchReachesTheClient(t *testing.T) {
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
		_, _ = w.Write([]byte(`{"files":false}`))
	}))
	defer server.Close()
	c.config.ServerURL = server.URL

	c.probeServer()
	if c.filesAllowed() {
		t.Fatal("client did not apply files:false")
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
		Allowed bool `json:"files_allowed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Allowed {
		t.Fatal("UI state still advertises file sharing as enabled")
	}

	search := httptest.NewRequest(http.MethodPost, "/search", strings.NewReader(`{"query":"notes"}`))
	search.Header.Set("X-F2F-Token", "tokensecret")
	searchRec := httptest.NewRecorder()
	c.handleUI(searchRec, search)
	if searchRec.Code != http.StatusForbidden {
		t.Fatalf("search: %d %s", searchRec.Code, searchRec.Body.String())
	}
	if !strings.Contains(homePage, `id="files-disabled"`) || !strings.Contains(homePage, "function paintFiles()") {
		t.Fatal("the page does not show the administrator file switch")
	}
}
