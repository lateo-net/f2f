package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestServerInfoCacheCoalescesErrors checks that a failed probe is reused for
// the cache window instead of triggering an immediate request burst.
func TestServerInfoCacheCoalescesErrors(t *testing.T) {
	c := &Client{}
	c.serverConfigMu.Lock()
	defer c.serverConfigMu.Unlock()
	_, firstErr := c.getServerInfo("://bad", 1, 1)
	if firstErr == nil {
		t.Fatal("invalid server URL unexpectedly succeeded")
	}
	if !c.serverInfoValid || c.serverInfoErr == nil {
		t.Fatal("probe error was not cached")
	}
	_, secondErr := c.getServerInfo("://bad", 1, 1)
	if secondErr == nil || secondErr.Error() != firstErr.Error() {
		t.Fatalf("cached error = %v, first = %v", secondErr, firstErr)
	}
}

// TestServerInfoCacheCoalescesProbes checks that identical probes share one
// HTTP request, while a configuration generation change invalidates the cache.
func TestServerInfoCacheCoalescesProbes(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := &Client{config: Config{ServerURL: srv.URL}}
	c.serverConfigMu.Lock()
	defer c.serverConfigMu.Unlock()
	if _, err := c.getServerInfo(srv.URL, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := c.getServerInfo(srv.URL, 1, 1); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("identical probes made %d HTTP requests", got)
	}
	if _, err := c.getServerInfo(srv.URL, 2, 1); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("generation change made %d HTTP requests, want 2", got)
	}
}
