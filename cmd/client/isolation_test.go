package main

import (
	"encoding/json"
	"testing"
	"time"

	"f2f/internal/files"
	"f2f/internal/session"
)

// TestFilesOfferedOnKeepsTheShareLimit checks that a peer search on one
// community does not list a folder limited to another community.
func TestFilesOfferedOnKeepsTheShareLimit(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{
		{Name: "amis", ID: "amis-id", Secret: "secret-amis"},
		{Name: "travail", ID: "work-id", Secret: "secret-work"},
	}
	c.config.SharedDirs = []SharedDir{
		{Path: "/tmp"},
		{Path: "/tmp", Community: "amis"},
		{Path: "/tmp", Community: "work-id"},
	}
	c.fileIdx["all.txt"] = files.FileMeta{Name: "all.txt", Size: 4, Path: "/tmp/all.txt"}
	c.fileIdx["amis.txt"] = files.FileMeta{Name: "amis.txt", Size: 4, Path: "/tmp/amis.txt", Community: "amis"}
	c.fileIdx["work.txt"] = files.FileMeta{Name: "work.txt", Size: 4, Path: "/tmp/work.txt", Community: "work-id"}

	got := c.filesOfferedOn("amis-id", "txt", "")
	names := map[string]bool{}
	for _, m := range got {
		if m.Path != "" {
			t.Fatalf("path published: %+v", m)
		}
		names[m.Name] = true
	}
	if !names["all.txt"] || !names["amis.txt"] || names["work.txt"] || len(got) != 2 {
		t.Fatalf("amis offer %+v", got)
	}
	if len(c.filesOfferedOn("missing", "txt", "")) != 0 {
		t.Fatal("unknown session offered files")
	}
}

// TestHandleGetRefusesAnotherCommunityShare checks that knowing the name is
// not enough to download a file limited to another community.
func TestHandleGetRefusesAnotherCommunityShare(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{
		{Name: "amis", ID: "amis-id", Secret: "secret-amis"},
		{Name: "travail", ID: "work-id", Secret: "secret-work"},
	}
	c.fileIdx["work.txt"] = files.FileMeta{Name: "work.txt", Path: "/tmp/work.txt", Size: 4, Community: "work-id"}
	payload, err := json.Marshal(files.GetReq{Name: "work.txt"})
	if err != nil {
		t.Fatal(err)
	}
	c.handleGet("peer0123", "amis-id", payload)
	if len(c.uploads) != 0 {
		t.Fatalf("upload started: %+v", c.uploads)
	}
}

// TestSearchRespDropsAnotherCommunityShare checks that an older peer cannot
// place another community's file in the current session's results.
func TestSearchRespDropsAnotherCommunityShare(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{
		{Name: "amis", ID: "amis-id", Secret: "secret-amis"},
	}
	c.peers["amis-id"] = []PeerView{{PeerID: "peer0123"}}
	c.searchQuery = "txt"
	c.searchUntil = time.Now().Add(time.Minute)
	c.searchPeerGeneration = map[string]uint64{"amis-id\x00peer0123": c.searchGeneration}
	c.searchResults = map[string][]SearchHit{}
	payload, err := json.Marshal(files.SearchResp{Files: []files.FileMeta{
		{Name: "amis.txt", Size: 4},
		{Name: "work.txt", Size: 4, Community: "travail"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	c.handleSearchResp("peer0123", "amis-id", payload)
	got := c.searchResults["latest"]
	if len(got) != 1 || got[0].Name != "amis.txt" {
		t.Fatalf("hits %+v", got)
	}
}

// TestChatUsesDirectLinkOnlyForItsCommunity checks that a room message is
// not written on a link opened for another community.
func TestChatUsesDirectLinkOnlyForItsCommunity(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const peer = "bbbbbbbbbbbbbbbb"
	c.conns = map[string]*session.SecureConn{peer: {}}
	c.linkCommunity = map[string]string{peer: "amis-id"}
	c.peers = map[string][]PeerView{"amis-id": {{PeerID: peer}}}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.chatUsesDirectLink(peer, "amis-id") {
		t.Fatal("same community should use the direct link")
	}
	if c.chatUsesDirectLink(peer, "work-id") {
		t.Fatal("another community used the shared link")
	}
	if c.chatUsesDirectLink(peer, "") {
		t.Fatal("empty community used the direct link")
	}
}

// TestRelayModeIsScopedByCommunity checks that a relay fallback for one
// community neither authorizes nor disables routing in another community.
func TestRelayModeIsScopedByCommunity(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const (
		peer = "bbbbbbbbbbbbbbbb"
		cidA = "amis-id"
		cidB = "work-id"
	)
	c.mu.Lock()
	c.setRelayModeLocked(peer, cidA)
	if !c.relayModeFor(peer, cidA) || c.relayModeFor(peer, cidB) {
		c.mu.Unlock()
		t.Fatal("relay fallback leaked between communities")
	}
	c.clearRelayModeLocked(peer, cidA)
	if c.relayModeFor(peer, cidA) {
		c.mu.Unlock()
		t.Fatal("relay fallback was not cleared")
	}
	c.mu.Unlock()
}

// TestSearchRefusesRevokedSender checks that a search cannot consume the
// peer rate-limit budget or produce a response after admission is removed.
func TestSearchRefusesRevokedSender(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const from = "bbbbbbbbbbbbbbbb"
	const community = "community"
	payload, err := json.Marshal(files.SearchReq{Query: "file"})
	if err != nil {
		t.Fatal(err)
	}
	c.handleSearch(from, community, payload)
	if _, ok := c.searchSeen[from]; ok {
		t.Fatal("revoked sender was allowed to search")
	}
}

// TestDirectLinkIgnoresAnotherCommunityRelayFlag checks that a relay fallback
// for community B does not disable a live direct session owned by community A.
func TestDirectLinkIgnoresAnotherCommunityRelayFlag(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const (
		peer = "bbbbbbbbbbbbbbbb"
		cidA = "amis-id"
		cidB = "work-id"
	)
	sec := new(session.SecureConn)
	c.mu.Lock()
	c.conns[peer] = sec
	c.linkCommunity[peer] = cidA
	c.peers[cidA] = []PeerView{{PeerID: peer}}
	c.peers[cidB] = []PeerView{{PeerID: peer}}
	c.setRelayModeLocked(peer, cidB)
	if !c.chatUsesDirectLink(peer, cidA) {
		c.mu.Unlock()
		t.Fatal("another community's relay flag disabled the direct link")
	}
	if c.chatUsesDirectLink(peer, cidB) {
		c.mu.Unlock()
		t.Fatal("community B used community A's direct link")
	}
	c.mu.Unlock()
}

// TestDirectWriteRechecksCapturedSession checks that a replaced session cannot
// receive a frame captured before the replacement.
func TestDirectWriteRechecksCapturedSession(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const (
		peer = "bbbbbbbbbbbbbbbb"
		cid  = "amis-id"
	)
	old := new(session.SecureConn)
	replacement := new(session.SecureConn)
	c.mu.Lock()
	c.conns[peer] = replacement
	c.linkCommunity[peer] = cid
	c.peers[cid] = []PeerView{{PeerID: peer}}
	c.mu.Unlock()
	if err := c.writeDirectMessage(peer, cid, old, []byte("frame")); err != errDirectConnectionChanged {
		t.Fatalf("replaced session write error = %v", err)
	}
}

// TestSendPMRefusesAnUnknownCommunity checks that a private message is not
// sealed with the first joined community when the caller names none.
func TestSendPMRefusesAnUnknownCommunity(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{
		{Name: "amis", ID: "amis-id", Secret: "secret-amis"},
	}
	if err := c.sendPM("", "bbbbbbbbbbbbbbbb", "bonjour"); err == nil {
		t.Fatal("empty community should be refused")
	}
	if len(c.chatOutbox) != 0 {
		t.Fatalf("queued %+v", c.chatOutbox)
	}
}

// TestDirectConnectionCannotBeReplacedAcrossCommunities checks the connection
// invariant used by chat, wall, search, and transfer routing.
func TestDirectConnectionCannotBeReplacedAcrossCommunities(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const peer = "bbbbbbbbbbbbbbbb"
	first := new(session.SecureConn)
	second := new(session.SecureConn)
	c.mu.Lock()
	if !c.installDirectConnLocked(peer, "amis-id", first) {
		c.mu.Unlock()
		t.Fatal("first direct connection was refused")
	}
	c.setLinkCommunityLocked(peer, "work-id")
	if c.installDirectConnLocked(peer, "work-id", second) {
		c.mu.Unlock()
		t.Fatal("a second community replaced the direct connection")
	}
	if c.conns[peer] != first || c.linkCommunity[peer] != "amis-id" {
		c.mu.Unlock()
		t.Fatalf("connection metadata changed: %+v", c.conns[peer])
	}
	// An old loop for the second session must not remove the live first one.
	c.removeDirectConnLocked(peer, "work-id", second)
	if c.conns[peer] != first {
		c.mu.Unlock()
		t.Fatal("stale cleanup removed the live connection")
	}
	c.removeDirectConnLocked(peer, "amis-id", first)
	if _, ok := c.conns[peer]; ok {
		c.mu.Unlock()
		t.Fatal("owning cleanup did not remove the connection")
	}
	c.mu.Unlock()
}

// TestAdmittedDirectConnectionRequiresMembership checks that the routing
// invariant alone is not enough: a peer must also be in the current community.
func TestAdmittedDirectConnectionRequiresMembership(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const peer = "bbbbbbbbbbbbbbbb"
	sec := new(session.SecureConn)
	c.mu.Lock()
	if c.installAdmittedDirectConnLocked(peer, "amis-id", sec) {
		c.mu.Unlock()
		t.Fatal("connection installed without community membership")
	}
	c.peers["amis-id"] = []PeerView{{PeerID: peer}}
	if c.installAdmittedDirectConnLocked(peer, "amis-id", sec) {
		c.mu.Unlock()
		t.Fatal("connection installed with a stale peer list")
	}
	c.peerListOK["amis-id"] = true
	if !c.installAdmittedDirectConnLocked(peer, "amis-id", sec) {
		c.mu.Unlock()
		t.Fatal("current member with a fresh list was refused")
	}
	c.mu.Unlock()
}

// TestMessagesRequireCurrentSenderAdmission covers both direct and relay
// entry points, which converge in handleMessage.
func TestMessagesRequireCurrentSenderAdmission(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "amis-id"
	const peer = "bbbbbbbbbbbbbbbb"
	c.handleMessage(peer, cid, []byte("CHAT salut"))
	if len(c.chat[cid]) != 0 {
		t.Fatal("message accepted from a peer absent from the community")
	}
	c.mu.Lock()
	c.peers[cid] = []PeerView{{PeerID: peer}}
	c.mu.Unlock()
	c.handleMessage(peer, cid, []byte("CHAT salut"))
	if len(c.chat[cid]) != 1 {
		t.Fatal("message from a current member was not accepted")
	}
}
