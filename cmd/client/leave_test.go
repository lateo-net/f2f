package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestForgetCommunityDropsRestrictedShare checks that leaving removes the
// community, its wall, and shares limited to it, and keeps the rest.
func TestForgetCommunityDropsRestrictedShare(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("F2F_CLIENT_DIR", dir)
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{
		{Name: "famille", ID: "id-famille", Secret: "secret-famille"},
		{Name: "travail", ID: "id-travail", Secret: "secret-travail"},
	}
	c.config.SharedDirs = []SharedDir{
		{Path: filepath.Join(dir, "photos"), Community: "famille"},
		{Path: filepath.Join(dir, "tous"), Community: ""},
	}
	c.peers["id-famille"] = []PeerView{{PeerID: "aaaaaaaaaaaaaaaa"}}
	c.wall["id-famille"] = []ChatMsg{{Text: "bonjour"}}
	c.chat["id-famille"] = []ChatMsg{{Text: "salon"}}
	c.creatorOf["id-famille"] = true
	c.moderator = true
	c.mu.Unlock()
	if err := os.MkdirAll(statePath("walls"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.wallPath("id-famille"), []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}

	c.forgetCommunity("id-famille", "famille")

	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.config.Communities) != 1 || c.config.Communities[0].Name != "travail" {
		t.Fatalf("communities: %+v", c.config.Communities)
	}
	if len(c.config.SharedDirs) != 1 || c.config.SharedDirs[0].Community != "" {
		t.Fatalf("shares: %+v", c.config.SharedDirs)
	}
	if _, ok := c.peers["id-famille"]; ok {
		t.Fatal("peer list of the left community should be dropped")
	}
	if _, ok := c.wall["id-famille"]; ok {
		t.Fatal("local wall should be dropped")
	}
	if c.creatorOf["id-famille"] || c.moderator {
		t.Fatal("creator flag should be cleared")
	}
	if _, err := os.Stat(c.wallPath("id-famille")); !os.IsNotExist(err) {
		t.Fatalf("wall file should be removed, err=%v", err)
	}
}

// TestWallFileSurvivesRestart checks that a wall written by this client is reloaded
// by the next process from the same data directory.
func TestWallFileSurvivesRestart(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.wall["id-famille"] = []ChatMsg{{From: "aaaaaaaaaaaaaaaa", Text: "bonjour", TS: 10}}
	c.mu.Unlock()
	c.saveWall("id-famille")

	again, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	again.loadWalls()
	again.mu.RLock()
	defer again.mu.RUnlock()
	msgs := again.wall["id-famille"]
	if len(msgs) != 1 || msgs[0].Text != "bonjour" {
		t.Fatalf("wall = %+v", msgs)
	}
}

// TestClaimTargetRejectsAnotherName checks that /claim with a foreign name
// is recognized, and that a bare /claim stays bound to the open community.
func TestClaimTargetRejectsAnotherName(t *testing.T) {
	if name, ok := claimTarget("/claim"); !ok || name != "" {
		t.Fatalf("bare claim: %q %v", name, ok)
	}
	name, ok := claimTarget("/claim Famille")
	if !ok || name != "Famille" {
		t.Fatalf("named claim: %q %v", name, ok)
	}
	if _, ok := claimTarget("/help"); ok {
		t.Fatal("/help is not a claim")
	}
}
