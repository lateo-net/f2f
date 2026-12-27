package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	clientapi "f2f/internal/client"
	"f2f/internal/protocol"
	"f2f/internal/session"
)

// newKnownPeersTestClient creates an isolated client with one joined community.
func newKnownPeersTestClient(t *testing.T) (*Client, string, string) {
	t.Helper()
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	communityID := protocol.CommunityID("test", "test-secret-with-letters-123")
	peerID := strings.Repeat("0", 64)
	c.config.Communities = []CommunityConfig{{ID: communityID, Name: "test", Secret: "test-secret-with-letters-123"}}
	return c, communityID, peerID
}

// TestKnownPeersSaveCapsEntries checks that an oversized in-memory hint set is
// reduced to the persistent bound and can be loaded again.
func TestKnownPeersSaveCapsEntries(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	c.knownPeers[communityID] = make(map[string]KnownPeer, maxKnownPeersEntries+1)
	for i := 0; i < maxKnownPeersEntries+1; i++ {
		peerID := fmt.Sprintf("%064x", i+1)
		c.knownPeers[communityID][peerID] = KnownPeer{PeerID: peerID, Endpoint: "127.0.0.1:40000"}
	}
	if err := c.saveKnownPeers(); err != nil {
		t.Fatal(err)
	}
	c.knownPeers = make(map[string]map[string]KnownPeer)
	if err := c.loadKnownPeers(); err != nil {
		t.Fatal(err)
	}
	if got := len(c.knownPeers[communityID]); got != maxKnownPeersEntries {
		t.Fatalf("restored known peer count = %d, want %d", got, maxKnownPeersEntries)
	}
}

// TestKnownPeersSaveRespectsFileBound checks that long endpoint hints are
// truncated by sealed file size, not only by entry count.
func TestKnownPeersSaveRespectsFileBound(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	c.knownPeers[communityID] = make(map[string]KnownPeer, 300)
	private := strings.Repeat("a", maxKnownPeerEndpointLen)
	public := strings.Repeat("b", maxKnownPeerEndpointLen)
	for i := 0; i < 300; i++ {
		peerID := fmt.Sprintf("%064x", i+1)
		c.knownPeers[communityID][peerID] = KnownPeer{PeerID: peerID, Endpoint: private, PublicEndpoint: public}
	}
	if err := c.saveKnownPeers(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(statePath("known-peers.enc"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > maxKnownPeersFile {
		t.Fatalf("sealed file size = %d, limit = %d", info.Size(), maxKnownPeersFile)
	}
	c.knownPeers = make(map[string]map[string]KnownPeer)
	if err := c.loadKnownPeers(); err != nil {
		t.Fatal(err)
	}
	if got := len(c.knownPeers[communityID]); got == 0 || got >= 300 {
		t.Fatalf("restored known peer count = %d, want a nonempty truncated set", got)
	}
}

// TestKnownPeersRoundTripIsEncryptedAndDoesNotAdmitPeers checks the disk format
// and the strict-admission boundary after a restart.
func TestKnownPeersRoundTripIsEncryptedAndDoesNotAdmitPeers(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	private := "192.168.1.20:40000"
	public := "203.0.113.10:40001"
	c.knownPeers[communityID] = map[string]KnownPeer{
		peerID: {PeerID: peerID, Endpoint: private, PublicEndpoint: public},
	}
	if err := c.saveKnownPeers(); err != nil {
		t.Fatal(err)
	}
	path := statePath("known-peers.enc")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("known peers mode = %o", info.Mode().Perm())
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte(private)) || bytes.Contains(blob, []byte(public)) {
		t.Fatal("known peers file contains plaintext endpoints")
	}

	c.knownPeers = make(map[string]map[string]KnownPeer)
	c.peers = make(map[string][]PeerView)
	if err := c.loadKnownPeers(); err != nil {
		t.Fatal(err)
	}
	if _, admitted := c.peers[communityID]; admitted {
		t.Fatal("loading known peers populated the admission list")
	}
	got := c.knownEndpointsLocked(communityID, peerID)
	want := []string{private, public}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("restored endpoints = %v, want %v", got, want)
	}

	blob[len(blob)-1] ^= 1
	if err := os.WriteFile(path, blob, 0600); err != nil {
		t.Fatal(err)
	}
	c.knownPeers = make(map[string]map[string]KnownPeer)
	if err := c.loadKnownPeers(); err == nil {
		t.Fatal("tampered known peers file was accepted")
	}
}

// TestFailedPresenceInvalidatesAdmission checks that a rejected heartbeat
// immediately closes the new-dial path without requiring a server restart.
func TestFailedPresenceInvalidatesAdmission(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "banned", http.StatusForbidden)
	}))
	defer server.Close()
	c.config.ServerURL = server.URL
	c.peerListOK[communityID] = true
	c.sendPresence(false)
	c.mu.RLock()
	fresh := c.peerListOK[communityID]
	c.mu.RUnlock()
	if fresh {
		t.Fatal("failed presence left automatic admission fresh")
	}
}

// TestStaleListKeepsExistingDirectSession checks the outage exception: a
// failed refresh blocks new installs but does not invalidate an installed link.
func TestStaleListKeepsExistingDirectSession(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	sec := new(session.SecureConn)
	c.mu.Lock()
	c.peers[communityID] = []PeerView{{PeerID: peerID, Endpoint: "127.0.0.1:40000"}}
	c.conns[peerID] = sec
	c.linkCommunity[peerID] = communityID
	c.peerListOK[communityID] = false
	current := c.directMessageCurrentLocked(peerID, communityID, sec)
	c.mu.Unlock()
	if !current {
		t.Fatal("existing direct session was invalidated by a stale list")
	}
}

// TestConfigUpdatesInvalidatePeerAdmission checks that changing either a
// community or its server requires a fresh list before another dial.
func TestConfigUpdatesInvalidatePeerAdmission(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	const peerID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	c.peers[communityID] = []PeerView{{PeerID: peerID, Endpoint: "127.0.0.1:40000"}}
	c.peerListOK[communityID] = true
	comm := c.config.Communities[0]

	c.mu.Lock()
	if err := c.storeCommunityConfigLocked(comm.Name, comm.Secret, communityID, ""); err != nil {
		c.mu.Unlock()
		t.Fatal(err)
	}
	if c.peerListOK[communityID] {
		c.mu.Unlock()
		t.Fatal("community update left admission fresh")
	}
	c.peerListOK[communityID] = true
	if err := c.storeCommunityConfigLocked(comm.Name, comm.Secret, communityID, "http://new-server.invalid"); err != nil {
		c.mu.Unlock()
		t.Fatal(err)
	}
	if c.peerListOK[communityID] {
		c.mu.Unlock()
		t.Fatal("server update left admission fresh")
	}
	c.mu.Unlock()
}

// TestAutoConnectRetriesAfterBackoff checks that an expired retry timestamp
// permits a real local handshake and installs the resulting session.
func TestAutoConnectRetriesAfterBackoff(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	remote, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	local := c.identity
	if local.ID > remote.ID {
		// autoConnectCommunity lets the lower peer ID initiate the link.
		local, remote = remote, local
		c.identity = local
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	secret := c.config.Communities[0].Secret
	c.config.ServerURL = "http://127.0.0.1:1"
	c.peers[communityID] = []PeerView{{PeerID: remote.ID, Endpoint: ln.Addr().String()}}
	c.peerListOK[communityID] = true
	key := communityID + "|" + remote.ID
	c.dialRetryAt[key] = time.Now().Add(time.Hour)
	c.autoConnectCommunity(communityID)
	c.mu.RLock()
	dialing := c.dialing[key]
	c.mu.RUnlock()
	if dialing {
		t.Fatal("dial started before the retry backoff expired")
	}

	c.mu.Lock()
	c.dialRetryAt[key] = time.Now().Add(-time.Second)
	c.mu.Unlock()
	handshaken := make(chan error, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			handshaken <- err
			return
		}
		defer conn.Close()
		if _, _, _, err := clientapi.HandleHandshake(conn, remote); err != nil {
			handshaken <- err
			return
		}
		localNonce, remoteNonce, err := session.ExchangeNonces(conn)
		if err != nil {
			handshaken <- err
			return
		}
		sendKey, recvKey := session.DeriveSessionKeys(secret, localNonce, remoteNonce, false)
		sec, err := session.NewSecureConn(conn, sendKey, recvKey)
		if err != nil {
			handshaken <- err
			return
		}
		handshaken <- nil
		<-stop
		sec.Close()
	}()

	c.autoConnectCommunity(communityID)
	select {
	case err := <-handshaken:
		if err != nil {
			t.Fatalf("local retry handshake failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("automatic retry did not reach the local peer")
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		c.mu.RLock()
		connected := c.conns[remote.ID] != nil
		retry := c.dialRetryAt[key]
		c.mu.RUnlock()
		if connected && retry.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("retry did not install a session: connected=%v retry=%v", connected, retry)
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.mu.Lock()
	sec := c.revokeDirectConnLocked(remote.ID, communityID)
	c.mu.Unlock()
	if sec != nil {
		sec.Close()
	}
}

// TestAutoConnectRequiresFreshListAndBackoff checks that stale admission and
// a pending retry both prevent a new automatic dial.
func TestAutoConnectRequiresFreshListAndBackoff(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	peerID := strings.Repeat("f", 64)
	key := communityID + "|" + peerID
	c.config.ServerURL = "http://127.0.0.1:1"
	c.identity.ID = strings.Repeat("0", 64)
	c.peers[communityID] = []PeerView{{PeerID: peerID, Endpoint: "127.0.0.1:1"}}
	c.peerListOK[communityID] = false
	c.autoConnectCommunity(communityID)
	c.mu.RLock()
	_, dialing := c.dialing[key]
	c.mu.RUnlock()
	if dialing {
		t.Fatal("dial started without a fresh peer list")
	}

	c.mu.Lock()
	c.peerListOK[communityID] = true
	c.dialRetryAt[key] = time.Now().Add(time.Hour)
	c.mu.Unlock()
	c.autoConnectCommunity(communityID)
	c.mu.RLock()
	_, dialing = c.dialing[key]
	c.mu.RUnlock()
	if dialing {
		t.Fatal("dial started during the retry backoff")
	}
}

// TestRefreshPeersAttachesKnownEndpointsOnlyAfterFreshList checks that a failed
// refresh invalidates automatic dialing without destroying the current list.
func TestRefreshPeersAttachesKnownEndpointsOnlyAfterFreshList(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	oldPrivate := "192.168.1.20:40000"
	oldPublic := "203.0.113.10:40001"
	c.knownPeers[communityID] = map[string]KnownPeer{
		peerID: {PeerID: peerID, Endpoint: oldPrivate, PublicEndpoint: oldPublic},
	}
	// Keep autoConnect from starting a real network dial in this test.
	c.identity.ID = strings.Repeat("f", 64)

	var fail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"peers": []map[string]any{{
			"peer_id": peerID, "endpoint": "10.0.0.8:40000", "public_endpoint": "198.51.100.8:40001", "last_seen": 1,
		}}})
	}))
	defer server.Close()
	c.config.ServerURL = server.URL

	c.refreshPeers()
	c.mu.RLock()
	fresh := c.peerListOK[communityID]
	views := append([]PeerView(nil), c.peers[communityID]...)
	c.mu.RUnlock()
	if !fresh || len(views) != 1 {
		t.Fatalf("fresh refresh state = %v, views = %d", fresh, len(views))
	}
	if len(views[0].KnownEndpoints) != 2 || views[0].KnownEndpoints[0] != oldPrivate || views[0].KnownEndpoints[1] != oldPublic {
		t.Fatalf("known hints were not attached after fresh admission: %v", views[0].KnownEndpoints)
	}

	fail.Store(true)
	c.refreshPeers()
	c.mu.RLock()
	fresh = c.peerListOK[communityID]
	views = append([]PeerView(nil), c.peers[communityID]...)
	c.mu.RUnlock()
	if fresh {
		t.Fatal("failed refresh left automatic dialing enabled")
	}
	if len(views) != 1 || views[0].Endpoint != "10.0.0.8:40000" {
		t.Fatalf("failed refresh changed the existing list: %+v", views)
	}
}
