package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestProbeServerMarksRateLimitAsHTTP checks that a 429 is recorded as an HTTP
// response, not as a network disconnection.
func TestProbeServerMarksRateLimitAsHTTP(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.ServerURL = srv.URL
	c.probeServer()
	if c.serverHTTPStatus != http.StatusTooManyRequests {
		t.Fatalf("serverHTTPStatus = %d", c.serverHTTPStatus)
	}
	if c.serverOK {
		t.Fatal("a 429 probe was marked healthy")
	}
}
