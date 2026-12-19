package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestProbeServerAcceptsASlowInfo checks that a public /v1/info slower than
// the old three-second wait still counts as connected.
func TestProbeServerAcceptsASlowInfo(t *testing.T) {
	if serverHTTPTimeout < 16*time.Second {
		t.Fatalf("server wait %s", serverHTTPTimeout)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/info" {
			http.NotFound(w, r)
			return
		}
		time.Sleep(3500 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL}}
	c.probeServer()
	c.mu.RLock()
	ok := c.serverOK
	detail := c.serverDetail
	c.mu.RUnlock()
	if !ok {
		t.Fatalf("slow info marked down: %s", detail)
	}
}

// TestProbeServerLogsTheServer checks that a link change names the probed
// server, and that switching address logs again even when both servers answer.
func TestProbeServerLogsTheServer(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	info := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/info" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}
	local := httptest.NewServer(http.HandlerFunc(info))
	defer local.Close()
	hosted := httptest.NewServer(http.HandlerFunc(info))
	defer hosted.Close()

	c := &Client{config: Config{ServerURL: local.URL}}
	c.probeServer()
	c.probeServer()
	if strings.Count(buf.String(), "connected to "+local.URL) != 1 {
		t.Fatalf("first server: %s", buf.String())
	}
	if strings.Contains(buf.String(), "disconnected") {
		t.Fatalf("steady probe logged a drop: %s", buf.String())
	}

	c.mu.Lock()
	c.config.ServerURL = hosted.URL
	c.mu.Unlock()
	c.probeServer()
	if !strings.Contains(buf.String(), "connected to "+hosted.URL) {
		t.Fatalf("switch: %s", buf.String())
	}

	c.mu.Lock()
	c.config.ServerURL = "http://127.0.0.1:1"
	c.mu.Unlock()
	c.probeServer()
	if !strings.Contains(buf.String(), "disconnected from http://127.0.0.1:1") {
		t.Fatalf("drop: %s", buf.String())
	}
}
