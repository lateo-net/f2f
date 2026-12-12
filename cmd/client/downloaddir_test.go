package main

import (
	"os"
	"path/filepath"
	"testing"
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
