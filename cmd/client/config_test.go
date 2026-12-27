package main

import (
	"bytes"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConfigSurvivesRestart checks that communities, shares, and the peer
// identity are still there when a new process reads the same data directory.
func TestConfigSurvivesRestart(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{{Name: "famille", Secret: "un secret assez long 1"}}
	c.config.SharedDirs = []SharedDir{{Path: "/tmp/photos", Community: "famille"}}
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		t.Fatal(err)
	}

	again, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := again.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if again.identity.ID != c.identity.ID {
		t.Fatalf("peer id changed: %s -> %s", c.identity.ID, again.identity.ID)
	}
	if len(again.config.Communities) != 1 || again.config.Communities[0].Name != "famille" {
		t.Fatalf("communities: %+v", again.config.Communities)
	}
	if again.config.Communities[0].ID == "" {
		t.Fatal("community id was not recomputed")
	}
	if len(again.config.SharedDirs) != 1 || again.config.SharedDirs[0].Path != "/tmp/photos" {
		t.Fatalf("shares: %+v", again.config.SharedDirs)
	}
}

// TestEphemeralGoRunDir checks that a go run binary directory is not a place to store config.
func TestEphemeralGoRunDir(t *testing.T) {
	if !ephemeralDir("/tmp/go-build123/b001/exe") {
		t.Fatal("go run directory should be ephemeral")
	}
	if ephemeralDir("/home/fred/bin") {
		t.Fatal("a normal install directory is stable")
	}
}

// TestAdoptFromCopiesState checks that an older config file is copied once, with its index.
func TestAdoptFromCopiesState(t *testing.T) {
	srcDir := t.TempDir()
	body := []byte(`{"communities":[{"name":"a","secret":"un secret assez long 1"}],"shared_dirs":[{"path":"/photos"}]}`)
	src := filepath.Join(srcDir, "f2f-config.json")
	if err := os.WriteFile(src, body, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "f2f-index.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if !configHasState(src) {
		t.Fatal("legacy file should count as state")
	}
	empty := filepath.Join(t.TempDir(), "f2f-config.json")
	if err := os.WriteFile(empty, []byte(`{"communities":[],"shared_dirs":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if configHasState(empty) {
		t.Fatal("empty file should be ignored")
	}

	dest := t.TempDir()
	adoptFrom(dest, src)
	got, err := os.ReadFile(filepath.Join(dest, "f2f-config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(body) {
		t.Fatalf("copied config = %s", got)
	}
	if _, err := os.Stat(filepath.Join(dest, "f2f-index.json")); err != nil {
		t.Fatal(err)
	}
}

// TestStartupConfigBlock checks that the client prints a closed configuration
// block and leaves out secrets, the private key, and the UI token.
func TestStartupConfigBlock(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.config.Communities = []CommunityConfig{{Name: "famille", Secret: "un secret assez long 1", ID: "2da7f8b7abcd"}}
	c.config.SharedDirs = []SharedDir{{Path: "/tmp/photos"}, {Path: "/tmp/notes", Community: "famille"}}
	c.config.UIToken = "tokensecret"
	c.config.HookTokens = map[string]string{"2da7f8b7abcd": "hooksecrettoken"}
	c.config.PrivateKey = "aabbccprivate"
	c.config.Nickname = "Fred"
	c.config.ListenAddr = "0.0.0.0:9999"
	c.mu.Unlock()

	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	c.logStartupConfig()
	got := buf.String()
	for _, want := range []string{
		configBanner,
		"[config] server http://localhost:8080",
		"[config] listen 0.0.0.0:9999",
		"[config] language fr_FR",
		"[config] nickname Fred",
		"[config] avatar none",
		"[config] communities 1",
		"[config] workflow hooks 1",
		"[config] community famille (2da7f8b7)",
		"[config] shared directories 2",
		"[config] share /tmp/photos (all communities)",
		"[config] share /tmp/notes (famille)",
		"[config] rate limit global off",
		"[config] index poll 960s",
		"[config] index running",
		"[config] git " + defaultGitRemote + " branch main auto off install off",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	open := strings.Index(got, configBanner)
	closeAt := strings.LastIndex(got, strings.Repeat("=", len(configBanner)))
	if open < 0 || closeAt <= open {
		t.Fatalf("configuration is not a closed block: %q", got)
	}
	for _, secret := range []string{"un secret assez long", "tokensecret", "aabbccprivate", "hooksecrettoken"} {
		if strings.Contains(got, secret) {
			t.Fatalf("secret leaked: %q", got)
		}
	}
}

// TestLoadConfigRemovesLegacyRecentPeers checks that loading an old
// configuration rewrites away the plaintext endpoint cache.
func TestLoadConfigRemovesLegacyRecentPeers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("F2F_CLIENT_DIR", dir)
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	privateKey := hex.EncodeToString(c.identity.PrivateKey)
	body := []byte(`{"private_key":"` + privateKey + `","communities":[],"shared_dirs":[],"recent_peers":{"peer":"192.168.1.20:40000"}}`)
	if err := os.WriteFile(filepath.Join(dir, "f2f-config.json"), body, 0600); err != nil {
		t.Fatal(err)
	}

	again, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := again.loadConfig(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "f2f-config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "recent_peers") || strings.Contains(string(got), "192.168.1.20") {
		t.Fatalf("legacy plaintext peer cache survived rewrite: %s", got)
	}
}

// TestOpenLocalUI checks that the tray action targets the real loopback page
// and that its log line does not repeat the access token.
func TestOpenLocalUI(t *testing.T) {
	c := &Client{}
	c.config.UIToken = "tokensecret"
	if got := c.uiURL(); got != "http://127.0.0.1:1337/?token=tokensecret" {
		t.Fatalf("uiURL = %q", got)
	}
	c.config.UIToken = ""
	if got := c.uiURL(); got != "http://127.0.0.1:1337/" {
		t.Fatalf("uiURL without token = %q", got)
	}

	c.config.UIToken = "tokensecret"
	var opened string
	prev := launchBrowser
	launchBrowser = func(url string) { opened = url }
	t.Cleanup(func() { launchBrowser = prev })

	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	c.openLocalUI()
	if opened != "http://127.0.0.1:1337/?token=tokensecret" {
		t.Fatalf("opened %q", opened)
	}
	if !strings.Contains(buf.String(), "open UI") || strings.Contains(buf.String(), "tokensecret") {
		t.Fatalf("log = %q", buf.String())
	}
}
