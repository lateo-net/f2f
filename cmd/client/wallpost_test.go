package main

import (
	"path/filepath"
	"testing"

	"f2f/internal/session"
)

// TestMemberCannotPostOnLockedWall checks the local gate used by the wall form and by forge notices.
func TestMemberCannotPostOnLockedWall(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "community-1"
	c.config.Communities = []CommunityConfig{{ID: cid, Name: "community"}}
	c.wallModOnly = map[string]bool{cid: true}
	c.creatorOf = map[string]bool{}
	if err := c.postWall(cid, "bonjour"); err == nil {
		t.Fatal("a member published on a moderator-only wall")
	}
	c.creatorOf[cid] = true
	if err := c.postWall(cid, "avis du modérateur"); err != nil {
		t.Fatal(err)
	}
	if len(c.wall[cid]) != 1 || c.wall[cid][0].From != c.identity.ID {
		t.Fatalf("moderator post: %+v", c.wall[cid])
	}
}

// TestKeepModeratorPostsLeavesReactionsAndHistory checks that a lock is not retroactive.
func TestKeepModeratorPostsLeavesReactionsAndHistory(t *testing.T) {
	const mod = "aa"
	const member = "bb"
	prev := []ChatMsg{{From: member, Text: "ancien", TS: 1}}
	next := []ChatMsg{
		{From: member, Text: "ancien", TS: 1, Reactions: map[string][]string{"ok": {member}}},
		{From: member, Text: "nouveau", TS: 2},
		{From: mod, Text: "avis", TS: 3},
	}
	got := keepModeratorPosts(prev, next, mod)
	if len(got) != 2 || got[0].Text != "ancien" || len(got[0].Reactions["ok"]) != 1 || got[1].Text != "avis" {
		t.Fatalf("filtered: %+v", got)
	}
}

// TestPeerWallIgnoredWhenLocked drops a live message that is not from the moderator.
func TestPeerWallIgnoredWhenLocked(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	t.Setenv("F2F_CLIENT_DIR", dir)
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "community-1"
	c.wallModOnly = map[string]bool{cid: true}
	c.wallAuthor = map[string]string{cid: "moderator-peer"}
	c.handleWall("someone-else", cid, []byte("WALL salut"))
	if len(c.wall[cid]) != 0 {
		t.Fatalf("member message stored: %+v", c.wall[cid])
	}
	c.handleWall("moderator-peer", cid, []byte("WALL annoncé"))
	if len(c.wall[cid]) != 0 {
		t.Fatalf("live wall frame stored: %+v", c.wall[cid])
	}
}

// TestWallNoticeStaysOnItsCommunity checks that a wall notice is not sent
// on a link opened for another community.
func TestWallNoticeStaysOnItsCommunity(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const shared = "community-shared"
	const other = "community-other"
	const peer = "bbbbbbbbbbbbbbbb"
	c.peers = map[string][]PeerView{
		shared: {{PeerID: peer}},
		other:  {{PeerID: peer}},
	}
	c.conns = map[string]*session.SecureConn{peer: {}}
	c.linkCommunity = map[string]string{peer: shared}
	c.relayMode = map[string]map[string]bool{}
	direct, relay := c.wallNoticePeers(other)
	if len(direct) != 0 || len(relay) != 0 {
		t.Fatalf("other community used the shared link: direct=%v relay=%v", direct, relay)
	}
	direct, relay = c.wallNoticePeers(shared)
	if len(direct) != 1 || direct[0] != peer || len(relay) != 0 {
		t.Fatalf("shared community: direct=%v relay=%v", direct, relay)
	}
	c.handleWall(peer, shared, []byte("WALL message d'une autre communauté"))
	if len(c.wall[shared]) != 0 {
		t.Fatalf("foreign frame stored: %+v", c.wall[shared])
	}
}
