package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestConfigRouteIsGone checks that the local UI no longer serves /config,
// which used to return community secrets, the private key, and the UI token.
func TestConfigRouteIsGone(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.UIToken = "tokensecret"
	req := httptest.NewRequest(http.MethodGet, "/config?token=tokensecret", nil)
	rec := httptest.NewRecorder()
	c.handleUI(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /config: %d %s", rec.Code, rec.Body.String())
	}
}
