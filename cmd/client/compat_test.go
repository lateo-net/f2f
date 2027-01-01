package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// TestNoteServerClaimMarksAnOlderOrDifferentServer checks that the banner
// flag follows the compatibility number published by GET /v1/info.
func TestNoteServerClaimMarksAnOlderOrDifferentServer(t *testing.T) {
	c := &Client{}
	c.noteServerClaim("", nil)
	if !c.serverCompatBad {
		t.Fatal("an older server should be marked incompatible")
	}
	c.noteServerClaim("0123456789ab 2026-12-13 dirty", nil)
	if !c.serverCompatBad {
		t.Fatal("a published version without compat should be incompatible")
	}
	same := protocol.Compat
	c.noteServerClaim("0123456789ab 2026-12-13 clean", &same)
	if c.serverCompatBad {
		t.Fatal("the current compat should stay compatible")
	}
	other := protocol.Compat + 1
	c.noteServerClaim("0123456789ab 2026-12-13 dirty", &other)
	if !c.serverCompatBad {
		t.Fatal("a different compat should be incompatible")
	}
}

// TestProbeServerMarksAnIncompatibleInfo checks that a successful /v1/info
// without the current compatibility number marks the connection banner.
func TestProbeServerMarksAnIncompatibleInfo(t *testing.T) {
	body := `{}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/info" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL}}
	c.probeServer()
	c.mu.RLock()
	ok, bad := c.serverOK, c.serverCompatBad
	c.mu.RUnlock()
	if !ok || !bad {
		t.Fatalf("old info ok=%v incompatible=%v", ok, bad)
	}

	body = `{"version":"0123456789ab 2026-12-13 clean","compat":` + strconv.Itoa(protocol.Compat) + `}`
	// The /v1/info cache would otherwise reuse the previous empty body.
	c.mu.Lock()
	c.configGeneration++
	c.mu.Unlock()
	c.probeServer()
	c.mu.RLock()
	ok, bad, ver := c.serverOK, c.serverCompatBad, c.serverVer
	c.mu.RUnlock()
	if !ok || bad || ver == "" {
		t.Fatalf("current info ok=%v incompatible=%v version=%q", ok, bad, ver)
	}
}

// TestPeerClaimDistinguishesAnOldServer checks that omitted claims stay
// unmarked, and that a published zero or different number is incompatible.
func TestPeerClaimDistinguishesAnOldServer(t *testing.T) {
	versionText, compat, known := peerClaim("", nil)
	if known || versionText != "" || compat != 0 {
		t.Fatalf("old server: %q %d %v", versionText, compat, known)
	}
	zero := 0
	versionText, compat, known = peerClaim("0123456789ab 2026-12-13 dirty", &zero)
	if !known || compat != 0 || versionText == "" {
		t.Fatalf("missing compat: %q %d %v", versionText, compat, known)
	}
	if !(PeerView{CompatKnown: true, Compat: 0}).incompatible() {
		t.Fatal("compat 0 should be incompatible")
	}
	same := protocol.Compat
	versionText, compat, known = peerClaim("0123456789ab 2026-12-13 clean", &same)
	if !known || compat != protocol.Compat {
		t.Fatalf("matching compat: %q %d %v", versionText, compat, known)
	}
	if (PeerView{CompatKnown: true, Compat: protocol.Compat}).incompatible() {
		t.Fatal("the current compat should stay compatible")
	}
	other := protocol.Compat + 1
	_, compat, known = peerClaim("build", &other)
	if !known || !(PeerView{CompatKnown: known, Compat: compat}).incompatible() {
		t.Fatal("a different compat should be incompatible")
	}
	if (PeerView{}).incompatible() {
		t.Fatal("an unmarked peer should still be dialed")
	}
}

// TestRefreshPeersMarksAnIncompatiblePeer checks that a published claim is
// copied into the member list, and that an older server leaves it unmarked.
func TestRefreshPeersMarksAnIncompatiblePeer(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	c.identity.ID = strings.Repeat("f", 64)
	compat := protocol.Compat + 1
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"peers": []map[string]any{{
			"peer_id": peerID, "endpoint": "10.0.0.8:40000", "last_seen": 1,
			"version": "0123456789ab 2026-12-13 dirty", "compat": compat,
		}}})
	}))
	defer server.Close()
	c.config.ServerURL = server.URL
	c.refreshPeers()
	c.mu.RLock()
	views := append([]PeerView(nil), c.peers[communityID]...)
	c.mu.RUnlock()
	if len(views) != 1 || !views[0].incompatible() || views[0].Version == "" {
		t.Fatalf("published claim: %+v", views)
	}

	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"peers": []map[string]any{{
			"peer_id": peerID, "endpoint": "10.0.0.8:40000", "last_seen": 1,
		}}})
	}))
	defer plain.Close()
	c.config.ServerURL = plain.URL
	c.refreshPeers()
	c.mu.RLock()
	views = append([]PeerView(nil), c.peers[communityID]...)
	c.mu.RUnlock()
	if len(views) != 1 || views[0].CompatKnown || views[0].incompatible() {
		t.Fatalf("old server claim: %+v", views)
	}
}

// TestAutoConnectSkipsAnIncompatiblePeer checks that a published mismatch
// never starts a direct dial, including after the retry backoff has expired.
func TestAutoConnectSkipsAnIncompatiblePeer(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	remote, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if c.identity.ID > remote.ID {
		c.identity, remote = remote, c.identity
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		conn.Close()
		accepted <- struct{}{}
	}()

	c.config.ServerURL = "http://127.0.0.1:1"
	c.peers[communityID] = []PeerView{{
		PeerID: remote.ID, Endpoint: ln.Addr().String(),
		Version: "0123456789ab 2026-12-13 dirty", Compat: protocol.Compat + 1, CompatKnown: true,
	}}
	c.peerListOK[communityID] = true
	c.autoConnectCommunity(communityID)
	c.mu.RLock()
	dialing := c.dialing[communityID+"|"+remote.ID]
	stopped := c.peerIncompatibleLocked(remote.ID, communityID)
	c.mu.RUnlock()
	if dialing || !stopped {
		t.Fatalf("incompatible peer dialing=%v stopped=%v", dialing, stopped)
	}
	select {
	case <-accepted:
		t.Fatal("automatic dial reached an incompatible peer")
	case <-time.After(200 * time.Millisecond):
	}
}

// TestHandshakeMismatchStopsFurtherDirectDials checks that a peer who answers
// with another protocol is not dialed again while the announced claim stays.
func TestHandshakeMismatchStopsFurtherDirectDials(t *testing.T) {
	c, communityID, _ := newKnownPeersTestClient(t)
	remote, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if c.identity.ID > remote.ID {
		c.identity, remote = remote, c.identity
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var accepts atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepts.Add(1)
			_, _ = conn.Write([]byte("OK old\n"))
			conn.Close()
		}
	}()

	c.config.ServerURL = "http://127.0.0.1:1"
	c.peers[communityID] = []PeerView{{PeerID: remote.ID, Endpoint: ln.Addr().String()}}
	c.peerListOK[communityID] = true
	c.autoConnectCommunity(communityID)
	deadline := time.Now().Add(3 * time.Second)
	for {
		c.mu.RLock()
		stopped := c.directStop[communityID+"|"+remote.ID] != ""
		dialing := c.dialing[communityID+"|"+remote.ID]
		c.mu.RUnlock()
		if stopped && !dialing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("handshake mismatch was not remembered")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if accepts.Load() != 1 {
		t.Fatalf("first handshake attempts = %d", accepts.Load())
	}
	c.autoConnectCommunity(communityID)
	time.Sleep(200 * time.Millisecond)
	if accepts.Load() != 1 {
		t.Fatalf("incompatible peer was dialed again: %d", accepts.Load())
	}
}

// TestVersionChangeKeepsAHandshakeStop checks that rewriting the unsigned
// version does not clear a remembered handshake stop. Only a new
// compatibility number, or the peer leaving, allows another direct dial.
func TestVersionChangeKeepsAHandshakeStop(t *testing.T) {
	c, communityID, peerID := newKnownPeersTestClient(t)
	c.peers[communityID] = []PeerView{{
		PeerID: peerID, Version: "old", Compat: protocol.Compat, CompatKnown: true,
	}}
	c.mu.Lock()
	c.noteDirectStopLocked(peerID, communityID)
	c.peers[communityID][0].Version = "new"
	c.reconcileDirectStopLocked(communityID, c.peers[communityID])
	stopped := c.directStop[communityID+"|"+peerID] != ""
	c.peers[communityID][0].Compat = protocol.Compat + 1
	c.reconcileDirectStopLocked(communityID, c.peers[communityID])
	cleared := c.directStop[communityID+"|"+peerID] == ""
	c.mu.Unlock()
	if !stopped {
		t.Fatal("a version-only change cleared the handshake stop")
	}
	if !cleared {
		t.Fatal("a new compatibility number did not clear the handshake stop")
	}
}

// TestVersionDirtyReadsTheAnnouncedTreeState checks that only a three-field
// version ending in dirty is marked. A clean or incomplete claim stays clear.
func TestVersionDirtyReadsTheAnnouncedTreeState(t *testing.T) {
	if !versionDirty("0123456789ab 2026-12-13 dirty") {
		t.Fatal("a dirty version should be marked")
	}
	if versionDirty("0123456789ab 2026-12-13 clean") || versionDirty("unknown") || versionDirty("") {
		t.Fatal("a clean or incomplete version was marked dirty")
	}
}

// TestHomePageHidesConnectForAnIncompatiblePeer checks the chat badge and
// that the Connect button is omitted when the direct link cannot open.
func TestHomePageHidesConnectForAnIncompatiblePeer(t *testing.T) {
	for _, part := range []string{
		`function incompatMark`,
		`p.incompatible`,
		`T.peer_incompatible`,
		`T.peer_incompatible_badge`,
		`function dirtyMark`,
		`T.peer_dirty`,
		`T.peer_dirty_badge`,
		`dirtyMark(p)`,
		`class="incompat"`,
		`(p.incompatible ? '' : '<button type="button" class="action-button action-secondary" data-act="connect"`,
		`state.server_incompatible`,
		`T.server_incompatible`,
	} {
		if !strings.Contains(homePage, part) {
			t.Fatalf("home page missing %s", part)
		}
	}
}
