package main

import (
	"path/filepath"
	"testing"
)

// TestMemberCannotPostOnLockedWall checks the local gate used by the wall form and by forge notices.
func TestMemberCannotPostOnLockedWall(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "community-1"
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
	if len(c.wall[cid]) != 1 {
		t.Fatalf("moderator message: %+v", c.wall[cid])
	}
}
