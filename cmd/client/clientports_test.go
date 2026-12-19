package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// listenPort returns the TCP port of the client's current peer listener.
func listenPort(t *testing.T, c *Client) int {
	t.Helper()
	c.mu.RLock()
	addr := c.config.ListenAddr
	c.mu.RUnlock()
	_, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// freeLocalPort asks the kernel for a port, then releases it.
func freeLocalPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// TestClientBindsInsideTheServerPortRange checks that a known range replaces
// an automatic port, and that a later range moves a listener that is outside it.
func TestClientBindsInsideTheServerPortRange(t *testing.T) {
	want := freeLocalPort(t)
	c := &Client{config: Config{ListenAddr: "127.0.0.1:0", ServerURL: "http://127.0.0.1:1"}}
	c.noteClientPorts([][]int{{want, want}})
	if err := c.startListener(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.mu.Lock()
		ln := c.ln
		c.ln = nil
		c.mu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
	})
	if got := listenPort(t, c); got != want {
		t.Fatalf("bound %d, want %d", got, want)
	}

	next := freeLocalPort(t)
	for next == want {
		next = freeLocalPort(t)
	}
	c.noteClientPorts([][]int{{next, next}})
	if got := listenPort(t, c); got != next {
		t.Fatalf("rebound %d, want %d", got, next)
	}
}

// TestFetchClientPortsReadsThePublicInfo checks the startup read of /v1/info.
func TestFetchClientPortsReadsThePublicInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/info" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_ports":     [][]int{{42000, 42010}},
			"peer_events_hold": true,
		})
	}))
	defer srv.Close()
	c := &Client{config: Config{ServerURL: srv.URL}}
	c.fetchClientPorts()
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.clientPorts) != 1 || c.clientPorts[0].Lo != 42000 || c.clientPorts[0].Hi != 42010 {
		t.Fatalf("ranges %+v", c.clientPorts)
	}
	if !c.peerEventsHold {
		t.Fatal("startup info should allow the peer-event wait")
	}
}

// TestFetchClientPortsLeavesTheWaitClosed checks that a missing hold flag
// keeps the client from opening GET /v1/peer-events.
func TestFetchClientPortsLeavesTheWaitClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"client_ports": [][]int{}})
	}))
	defer srv.Close()
	c := &Client{config: Config{ServerURL: srv.URL}, peerEventsHold: true}
	c.fetchClientPorts()
	if c.holdsPeerEvents() {
		t.Fatal("an older server should not start a peer-event wait")
	}
}
