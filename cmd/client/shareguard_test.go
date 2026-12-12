package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestClassifyShareBlocksSensitiveAndConfirmsHome covers the minimal share gate.
func TestClassifyShareBlocksSensitiveAndConfirmsHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix paths")
	}
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "f2f")
	t.Setenv("HOME", home)
	t.Setenv("F2F_CLIENT_DIR", cfg)

	docs := filepath.Join(home, "Documents")
	got, err := classifyShare(docs)
	if err != nil || got != docs {
		t.Fatalf("documents: %q %v", got, err)
	}
	if _, err := classifyShare(home); !errors.Is(err, errShareConfirm) {
		t.Fatalf("home: %v", err)
	}
	for _, p := range []string{"/etc", "/etc/ssh", "/", "relative", cfg, filepath.Join(home, ".config"), "/home", "/tmp"} {
		if _, err := classifyShare(p); !errors.Is(err, errShareRefused) {
			t.Fatalf("%s: %v", p, err)
		}
	}
	link := filepath.Join(home, "vers-etc")
	if err := os.Symlink("/etc", link); err != nil {
		t.Fatal(err)
	}
	if _, err := classifyShare(link); !errors.Is(err, errShareRefused) {
		t.Fatalf("symlink: %v", err)
	}

	// Another account under /home, with this home pointed there.
	account := "/home/f2f-share-user"
	t.Setenv("HOME", account)
	if _, err := classifyShare(account); !errors.Is(err, errShareConfirm) {
		t.Fatalf("account home: %v", err)
	}
	if _, err := classifyShare("/home"); !errors.Is(err, errShareRefused) {
		t.Fatal("/home should be refused")
	}
	if _, err := classifyShare("/home/someone"); !errors.Is(err, errShareRefused) {
		t.Fatal("other account should be refused")
	}
	if _, err := classifyShare("/home/f2f-share-user/Documents"); err != nil {
		t.Fatalf("inside account: %v", err)
	}
	disk := "/run/media/f2f-share-user/clef/photos"
	if got, err := classifyShare(disk); err != nil || got != disk {
		t.Fatalf("usb: %q %v", got, err)
	}
	for _, p := range []string{"/run", "/run/media", "/run/media/other/clef", "/run/user/1000"} {
		if _, err := classifyShare(p); !errors.Is(err, errShareRefused) {
			t.Fatalf("%s: %v", p, err)
		}
	}
	linkHome := t.TempDir()
	t.Setenv("HOME", linkHome)
	t.Setenv("F2F_CLIENT_DIR", filepath.Join(linkHome, ".config", "f2f"))
	shortcut := filepath.Join(linkHome, "usb")
	if err := os.Symlink("/run/media/"+filepath.Base(linkHome)+"/clef", shortcut); err != nil {
		t.Fatal(err)
	}
	if _, err := classifyShare(shortcut); !errors.Is(err, errShareRefused) {
		t.Fatalf("shortcut out of its folder: %v", err)
	}
	inside := filepath.Join(linkHome, "Documents")
	if err := os.Mkdir(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(linkHome, "alias")
	if err := os.Symlink(inside, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := classifyShare(alias); err != nil {
		t.Fatalf("shortcut staying in its folder: %v", err)
	}
	if !strings.Contains(homePage, "shareBrowse") || !strings.Contains(homePage, "share_refused") {
		t.Fatal("share confirmation is missing from the page")
	}
}

// TestAddSharedDirStoresHomeOnlyAfterConfirm keeps a broad share behind the flag.
func TestAddSharedDirStoresHomeOnlyAfterConfirm(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("F2F_CLIENT_DIR", filepath.Join(home, ".config", "f2f"))
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.addSharedDir(home, "", false); !errors.Is(err, errShareConfirm) {
		t.Fatalf("without confirm: %v", err)
	}
	if len(c.config.SharedDirs) != 0 {
		t.Fatalf("stored without confirm: %+v", c.config.SharedDirs)
	}
	if err := c.addSharedDir(home, "", true); err != nil {
		t.Fatal(err)
	}
	if len(c.config.SharedDirs) != 1 || c.config.SharedDirs[0].Path != home {
		t.Fatalf("stored: %+v", c.config.SharedDirs)
	}
	if err := c.addSharedDir("/etc", "", true); !errors.Is(err, errShareRefused) {
		t.Fatalf("confirm must not override a hard block: %v", err)
	}
}
