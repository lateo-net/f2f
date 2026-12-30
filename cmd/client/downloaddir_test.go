package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"f2f/internal/session"
)

// TestCleanDownloadDirRefusesAccountRootAndConfig keeps the key folder unshareable.
func TestCleanDownloadDirRefusesAccountRootAndConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("F2F_CLIENT_DIR", filepath.Join(home, ".config", "f2f"))
	if _, err := dataDir(); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanDownloadDir(home); err == nil {
		t.Fatal("the account root should be refused")
	}
	if _, err := cleanDownloadDir("/"); err == nil {
		t.Fatal("the filesystem root should be refused")
	}
	if _, err := cleanDownloadDir(filepath.Join(home, ".config", "f2f")); err == nil {
		t.Fatal("the configuration directory should be refused")
	}
	if _, err := cleanDownloadDir("downloads"); err == nil {
		t.Fatal("a relative path should be refused")
	}
	ok := filepath.Join(home, "Downloads", "f2f")
	got, err := cleanDownloadDir(ok)
	if err != nil || got != ok {
		t.Fatalf("got %q err %v", got, err)
	}
}

// TestSetDownloadDirSharesWhenAsked adds the folder to the share list only while the box is checked.
func TestSetDownloadDirSharesWhenAsked(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("F2F_CLIENT_DIR", filepath.Join(home, ".config", "f2f"))
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "reçus")
	if err := c.setDownloadDir(dir, false); err != nil {
		t.Fatal(err)
	}
	if c.config.ShareDownloads || len(c.config.SharedDirs) != 0 {
		t.Fatalf("share=%v dirs=%v", c.config.ShareDownloads, c.config.SharedDirs)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
	if err := c.setDownloadDir(dir, true); err != nil {
		t.Fatal(err)
	}
	if !c.config.ShareDownloads || len(c.config.SharedDirs) != 1 || c.config.SharedDirs[0].Path != dir {
		t.Fatalf("shared: %+v", c.config.SharedDirs)
	}
	other := filepath.Join(home, "autres")
	if err := c.setDownloadDir(other, true); err != nil {
		t.Fatal(err)
	}
	if len(c.config.SharedDirs) != 1 || c.config.SharedDirs[0].Path != other {
		t.Fatalf("old folder still shared: %+v", c.config.SharedDirs)
	}
	if err := c.setDownloadDir(other, false); err != nil {
		t.Fatal(err)
	}
	if c.config.ShareDownloads || len(c.config.SharedDirs) != 0 {
		t.Fatalf("still shared: %+v", c.config.SharedDirs)
	}
	part := c.downloadPartPath("../../secret.txt")
	if filepath.Base(part) != "secret.txt.part" || filepath.Dir(part) != other {
		t.Fatalf("part path %s", part)
	}
}

// TestDownloadDirSurvivesReload keeps the folder and the checkbox.
func TestDownloadDirSurvivesReload(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("F2F_CLIENT_DIR", filepath.Join(home, ".config", "f2f"))
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "boite")
	if err := c.setDownloadDir(dir, true); err != nil {
		t.Fatal(err)
	}
	again, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := again.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if again.config.DownloadDir != dir || !again.config.ShareDownloads {
		t.Fatalf("dir %q share %v", again.config.DownloadDir, again.config.ShareDownloads)
	}
	if len(again.config.SharedDirs) != 1 || again.config.SharedDirs[0].Path != dir {
		t.Fatalf("shares %+v", again.config.SharedDirs)
	}
}

// finishTestDownload publishes one small file through the download path.
func finishTestDownload(t *testing.T, c *Client, dir, name string) {
	t.Helper()
	const community = "community"
	peer := "peer0123"
	part := partFile(dir, name)
	c.config.DownloadDir = dir
	c.config.Communities = []CommunityConfig{{ID: community}}
	c.downloads = map[string]*Download{
		peer + "|" + name: {CommunityID: community, Name: name, PeerID: peer, Hash: "3a6eb0790f39ac87c94f3856b2dd2c5d110e6811602261a9a923d3bb23adc8b7", Status: "active", Path: part, Total: 4},
	}
	c.peers = map[string][]PeerView{community: {{PeerID: peer}}}
	c.peerScores = map[string]int64{}
	c.conns = map[string]*session.SecureConn{}
	c.handleBinaryData(peer, community, name, 0, []byte("data"), true)
	if got := c.downloads[peer+"|"+name]; got == nil || got.Status != "done" {
		t.Fatalf("download state = %+v", got)
	}
}

// TestSharedDownloadIndexesWhenFinished checks that a completed download in a
// shared download folder updates the index without waiting for the periodic check.
func TestSharedDownloadIndexesWhenFinished(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	dir := t.TempDir()
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.ShareDownloads = true
	c.config.SharedDirs = []SharedDir{{Path: dir}}
	finishTestDownload(t, c, dir, "got.txt")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.RLock()
		_, ok := c.fileIdx["got.txt"]
		c.mu.RUnlock()
		if ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("shared download was not indexed")
}

// TestUnsharedDownloadDoesNotIndex checks that a finished download stays out
// of the index while the download folder is not shared.
func TestUnsharedDownloadDoesNotIndex(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	dir := t.TempDir()
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	finishTestDownload(t, c, dir, "got.txt")
	time.Sleep(150 * time.Millisecond)
	c.mu.RLock()
	_, ok := c.fileIdx["got.txt"]
	c.mu.RUnlock()
	if ok {
		t.Fatal("unshared download entered the index")
	}
}
