package main

import (
	"path/filepath"
	"testing"
)

// TestBackupScopesAreCanonicalAndJoined checks that the experimental local
// endpoints cannot create records for an unknown community or a shared path.
func TestBackupScopesAreCanonicalAndJoined(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "community-a"
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{{ID: cid, Name: "famille", Secret: "secret"}}
	c.config.SharedDirs = []SharedDir{{Path: filepath.Join(t.TempDir(), "shared")}}
	c.mu.Unlock()

	if err := c.offerBackup("famille", 3); err != nil {
		t.Fatalf("offer by legacy name: %v", err)
	}
	if err := c.requestBackup(filepath.Join(t.TempDir(), "documents"), "famille"); err != nil {
		t.Fatalf("request by legacy name: %v", err)
	}
	c.mu.RLock()
	if len(c.config.BackupOffers) != 1 || c.config.BackupOffers[0].Community != cid {
		t.Fatalf("offer scope: %+v", c.config.BackupOffers)
	}
	if len(c.config.BackupJobs) != 1 || c.config.BackupJobs[0].Community != cid {
		t.Fatalf("job scope: %+v", c.config.BackupJobs)
	}
	c.mu.RUnlock()

	if err := c.offerBackup("unknown", 1); err == nil {
		t.Fatal("offer for an unknown community was accepted")
	}
	if err := c.requestBackup(filepath.Join(t.TempDir(), "other"), "unknown"); err == nil {
		t.Fatal("request for an unknown community was accepted")
	}
	if err := c.requestBackup(c.config.SharedDirs[0].Path, cid); err == nil {
		t.Fatal("a shared directory was accepted as a backup job")
	}
}

// TestForgetCommunityDropsScopedSecrets checks that leaving forgets workflow
// tokens and community-scoped backup records without touching another scope.
func TestForgetCommunityDropsScopedSecrets(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.indexPaused.Store(true)
	const (
		leftID   = "id-famille"
		keepID   = "id-travail"
		leftName = "famille"
	)
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{
		{ID: leftID, Name: leftName, Secret: "secret-famille"},
		{ID: keepID, Name: "travail", Secret: "secret-travail"},
	}
	c.config.HookTokens = map[string]string{
		leftID:   "token-famille",
		leftName: "legacy-token-famille",
		keepID:   "token-travail",
	}
	c.hookOn = map[string]bool{leftID: true, leftName: true, keepID: true}
	c.config.BackupOffers = []BackupOffer{
		{Community: leftID, QuotaGB: 1},
		{Community: leftName, QuotaGB: 2},
		{Community: keepID, QuotaGB: 3},
		{Community: "", QuotaGB: 4},
	}
	c.config.BackupJobs = []BackupJob{
		{Community: leftID, Path: "/left"},
		{Community: leftName, Path: "/legacy-left"},
		{Community: keepID, Path: "/keep"},
		{Community: "", Path: "/global"},
	}
	c.mu.Unlock()

	c.forgetCommunity(leftID, leftName)

	c.mu.RLock()
	defer c.mu.RUnlock()
	if _, ok := c.config.HookTokens[leftID]; ok {
		t.Fatal("canonical workflow token survived leave")
	}
	if _, ok := c.config.HookTokens[leftName]; ok {
		t.Fatal("legacy workflow token survived leave")
	}
	if c.config.HookTokens[keepID] != "token-travail" {
		t.Fatalf("other workflow token was removed: %+v", c.config.HookTokens)
	}
	if c.hookOn[leftID] || c.hookOn[leftName] || !c.hookOn[keepID] {
		t.Fatalf("hook pull state: %+v", c.hookOn)
	}
	if len(c.config.BackupOffers) != 2 || c.config.BackupOffers[0].Community != keepID || c.config.BackupOffers[1].Community != "" {
		t.Fatalf("backup offers after leave: %+v", c.config.BackupOffers)
	}
	if len(c.config.BackupJobs) != 2 || c.config.BackupJobs[0].Community != keepID || c.config.BackupJobs[1].Community != "" {
		t.Fatalf("backup jobs after leave: %+v", c.config.BackupJobs)
	}
}
