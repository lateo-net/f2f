package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	clientapi "f2f/internal/client"
	"f2f/internal/protocol"
)

// TestIncomingPeerRefreshesListBeforeReject checks that a member who dials
// before the local list has caught up is admitted after one server reload.
func TestIncomingPeerRefreshesListBeforeReject(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	remote, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/peers" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(clientapi.PeersResponse{Peers: []clientapi.PeerInfo{{
			PeerID:   remote.ID,
			Endpoint: "127.0.0.1:9",
		}}})
	}))
	defer srv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	c.mu.Lock()
	comm := c.config.Communities[0]
	c.config.ServerURL = srv.URL
	c.peers[communityID] = nil
	c.peerListOK[communityID] = true
	c.mu.Unlock()

	accepted := make(chan struct{})
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		close(accepted)
		c.handleIncoming(conn)
	}()

	sec, err := clientapi.DialPeer(ln.Addr().String(), comm.Secret, remote, communityID, c.identity.ID)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer sec.Close()
	<-accepted

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.RLock()
		installed := c.conns[remote.ID] != nil && c.linkCommunity[remote.ID] == communityID
		c.mu.RUnlock()
		if installed {
			c.mu.Lock()
			live := c.revokeDirectConnLocked(remote.ID, communityID)
			c.mu.Unlock()
			if live != nil {
				_ = live.Close()
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("incoming member was not admitted after the peer list reload")
}

// TestIncomingPeerStaysRejectedWhenReloadOmitsPeer checks that a reload which
// still omits the dialer does not install a session.
func TestIncomingPeerStaysRejectedWhenReloadOmitsPeer(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	remote, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(clientapi.PeersResponse{})
	}))
	defer srv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	c.mu.Lock()
	comm := c.config.Communities[0]
	c.config.ServerURL = srv.URL
	c.peers[communityID] = nil
	c.peerListOK[communityID] = true
	c.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		c.handleIncoming(conn)
	}()

	if _, err := clientapi.DialPeer(ln.Addr().String(), comm.Secret, remote, communityID, c.identity.ID); err == nil {
		t.Fatal("dialer completed a session the member list refused")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("incoming handshake did not finish")
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.conns[remote.ID] != nil {
		t.Fatal("rejected peer was installed")
	}
}

// TestIncomingAdmissionReloadIsReused checks that a second miss inside the
// reuse window does not fetch the member list again.
func TestIncomingAdmissionReloadIsReused(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	var fetches int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		_ = json.NewEncoder(w).Encode(clientapi.PeersResponse{})
	}))
	defer srv.Close()

	c.mu.Lock()
	comm := c.config.Communities[0]
	c.config.ServerURL = srv.URL
	generation := c.configGeneration
	c.peerListOK[communityID] = true
	c.mu.Unlock()

	c.refreshIncomingAdmission(comm, srv.URL, generation)
	c.refreshIncomingAdmission(comm, srv.URL, generation)
	if fetches != 1 {
		t.Fatalf("member list fetches = %d, want 1", fetches)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.peerAdmittedLocked(peerID, communityID) {
		t.Fatal("absent peer became admitted")
	}
}
