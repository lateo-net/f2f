package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"f2f/internal/client"
	"f2f/internal/protocol"
)

// TestRejoinCommunityRenewsJoinedPresence checks that a still-joined community
// can send a fresh presence after the server forgot it.
func TestRejoinCommunityRenewsJoinedPresence(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	secret := "a-test-community-secret"
	cid := protocol.CommunityID("Test", secret)
	var presence atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/presence" {
			http.NotFound(w, r)
			return
		}
		presence.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.identity = id
	c.config.ServerURL = srv.URL
	c.config.ListenAddr = "127.0.0.1:36925"
	c.config.Communities = []CommunityConfig{{Name: "Test", Secret: secret, ID: cid}}
	if err := c.rejoinCommunity(cid); err != nil {
		t.Fatal(err)
	}
	if presence.Load() != 1 {
		t.Fatalf("presence = %d", presence.Load())
	}
	if err := c.rejoinCommunity("missing"); err == nil {
		t.Fatal("unknown community rejoined")
	}
}

// TestNotMemberRetriesTheOriginalCall checks that the local client transport
// renews presence and replays a community read once.
func TestNotMemberRetriesTheOriginalCall(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	secret := "a-test-community-secret"
	cid := protocol.CommunityID("Test", secret)
	var admitted atomic.Bool
	var reads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/presence":
			admitted.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case "/v1/wall":
			reads.Add(1)
			if !admitted.Load() {
				http.Error(w, "not a member", http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"messages":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.identity = id
	c.config.ServerURL = srv.URL
	c.config.ListenAddr = "127.0.0.1:36925"
	c.config.Communities = []CommunityConfig{{Name: "Test", Secret: secret, ID: cid}}
	client.SetRejoin(c.rejoinCommunity)
	t.Cleanup(func() { client.SetRejoin(nil) })

	resp, err := httpClient.Get(srv.URL + "/v1/wall?community_id=" + cid)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%q", resp.StatusCode, body)
	}
	if reads.Load() != 2 {
		t.Fatalf("reads = %d", reads.Load())
	}
}

// TestProbeServerRejoinsWhenTheLinkReturns checks that a recovered /v1/info
// renews presence after this peer's return delay, without waiting for the
// next heartbeat once that delay has passed.
func TestProbeServerRejoinsWhenTheLinkReturns(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	secret := "a-test-community-secret"
	cid := protocol.CommunityID("Test", secret)
	var up atomic.Bool
	var presence atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/v1/info":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case "/v1/presence":
			presence.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.identity = id
	c.config.ServerURL = srv.URL
	c.config.ListenAddr = "127.0.0.1:36925"
	c.config.Communities = []CommunityConfig{{Name: "Test", Secret: secret, ID: cid}}
	c.probeServer()
	if c.serverOK {
		t.Fatal("down server marked healthy")
	}
	up.Store(true)
	// The /v1/info cache keeps a failed probe for two seconds.
	time.Sleep(2100 * time.Millisecond)
	c.probeServer()
	deadline := time.Now().Add(serverReturnDelay(id.ID) + 3*time.Second)
	for presence.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if presence.Load() == 0 {
		t.Fatal("presence was not renewed after the server returned")
	}
}
