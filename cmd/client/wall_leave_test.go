package main

import (
	"os"
	"testing"
)

// TestLateWallDownloadDoesNotResurrectLeftCommunity checks that a response
// already in flight when the community is left cannot recreate local wall state
// or its on-disk file after forgetCommunity has cleaned them up.
func TestLateWallDownloadDoesNotResurrectLeftCommunity(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.indexPaused.Store(true)
	const (
		leftID   = "id-famille"
		leftName = "famille"
	)
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{
		{ID: leftID, Name: leftName, Secret: "secret-famille"},
		{ID: "id-travail", Name: "travail", Secret: "secret-travail"},
	}
	c.mu.Unlock()
	c.forgetCommunity(leftID, leftName)

	// This is the state transition performed by a completed GET /v1/wall
	// response. No network is needed to exercise the late-publication bug.
	c.absorbWall(leftID, "secret-famille", 0, wallDownload{})

	c.mu.RLock()
	_, wallPresent := c.wall[leftID]
	_, tipPresent := c.wallTip[leftID]
	c.mu.RUnlock()
	if wallPresent || tipPresent {
		t.Fatalf("late wall response restored state: wall=%v tip=%v", wallPresent, tipPresent)
	}
	if _, err := os.Stat(c.wallPath(leftID)); !os.IsNotExist(err) {
		t.Fatalf("late wall response recreated the wall file, err=%v", err)
	}
}
