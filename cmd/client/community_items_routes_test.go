package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestCommunityItemUIRoutesAreDispatched ensures handleUI does not turn the
// registered community-item endpoints into its own 404 response.
func TestCommunityItemUIRoutesAreDispatched(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.UIToken = "tokensecret"
	for _, path := range []string{
		"/community-items-create",
		"/community-items-action",
		"/community-items-report",
		"/community-items-vote",
		"/community-items-react",
		"/community-items-ignore",
		"/community-items-archives",
		"/community-items-refresh",
	} {
		req := httptest.NewRequest(http.MethodGet, path+"?token=tokensecret", nil)
		rec := httptest.NewRecorder()
		c.handleUI(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: status = %d, want %d; body = %s", path, rec.Code, http.StatusMethodNotAllowed, rec.Body.String())
		}
	}
}
