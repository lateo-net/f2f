//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"f2f/internal/update"
	"f2f/internal/version"
)

func TestPrepareServerUpdatesDefaults(t *testing.T) {
	inet := prepareServerUpdates(&Config{})
	if !inet.Enabled || inet.Channel != update.ChannelStable || inet.Forge != update.ForgeGitHub || inet.URL != update.DefaultGitHubURL {
		t.Fatalf("internet: %+v", inet)
	}
	lan := prepareServerUpdates(&Config{AllowPrivate: true})
	if !lan.Enabled || lan.Channel != update.ChannelStable || lan.Forge != update.ForgeForgejo || lan.URL != "" {
		t.Fatalf("lan: %+v", lan)
	}
}

func TestPrepareServerUpdatesRejectsDev(t *testing.T) {
	p := prepareServerUpdates(&Config{ServerUpdates: &update.Config{Channel: update.ChannelDev}})
	if p.Enabled || p.URL != "" {
		t.Fatalf("dev stayed active: %+v", p)
	}
}

func TestPrepareServerUpdatesEnvImposesChannel(t *testing.T) {
	t.Setenv("F2F_SERVER_UPDATE_CHANNEL", "unstable")
	p := prepareServerUpdates(&Config{})
	if p.Channel != update.ChannelUnstable {
		t.Fatalf("channel: %+v", p)
	}
}

func TestServerUpdateCheckAndApply(t *testing.T) {
	commit := unusedServerCommit()
	oldFetch, oldBin, oldExe, oldRun, oldSync := fetchUpdateManifest, fetchUpdateServer, serverUpdateExecutable, serverUpdateRunning, syncInstalledConfig
	t.Cleanup(func() {
		fetchUpdateManifest, fetchUpdateServer, serverUpdateExecutable, serverUpdateRunning, syncInstalledConfig = oldFetch, oldBin, oldExe, oldRun, oldSync
	})
	syncInstalledConfig = func(string, string) error { return nil }
	fetchUpdateManifest = func(context.Context, update.Policy) (update.Manifest, error) {
		return update.Manifest{Commit: commit, Date: "2026-12-29", Seq: 1}, nil
	}
	fetchUpdateServer = func(context.Context, update.Policy, update.Manifest, string, string) ([]byte, error) {
		return []byte("new-server"), nil
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "f2f-server")
	if err := os.WriteFile(exe, []byte("old-server"), 0700); err != nil {
		t.Fatal(err)
	}
	serverUpdateExecutable = func() (string, error) { return exe, nil }
	serverUpdateRunning = func(string) bool { return false }

	out, err := captureStdout(t, func() error {
		return checkServerUpdate(update.Policy{Enabled: true, Source: update.SourceForge, Channel: update.ChannelStable, Forge: update.ForgeGitHub, URL: update.DefaultGitHubURL}, filepath.Join(dir, "server.json"))
	})
	if err != nil || !strings.Contains(out, "mise à jour disponible") || !strings.Contains(out, commit) {
		t.Fatalf("check: %q %v", out, err)
	}

	policy := update.Policy{Enabled: true, Source: update.SourceForge, Channel: update.ChannelStable, Forge: update.ForgeGitHub, URL: update.DefaultGitHubURL}
	out, err = captureStdout(t, func() error {
		return applyServerUpdate(policy, filepath.Join(dir, "server.json"), filepath.Join(dir, "server.json"))
	})
	if err != nil || !strings.Contains(out, "binaire mis à jour") {
		t.Fatalf("apply: %q %v", out, err)
	}
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != "new-server" {
		t.Fatalf("installed %q %v", got, err)
	}
	prev, err := os.ReadFile(exe + ".prev")
	if err != nil || string(prev) != "old-server" {
		t.Fatalf("prev %q %v", prev, err)
	}
	info, err := os.Stat(exe)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("mode %v %v", info.Mode(), err)
	}
}

func TestServerUpdateApplyRefusesRunning(t *testing.T) {
	oldRun := serverUpdateRunning
	t.Cleanup(func() { serverUpdateRunning = oldRun })
	serverUpdateRunning = func(string) bool { return true }
	err := applyServerUpdate(update.Policy{Enabled: true, URL: update.DefaultGitHubURL, Channel: update.ChannelStable, Source: update.SourceForge, Forge: update.ForgeGitHub}, "server.json", "server.json")
	if err == nil || !strings.Contains(err.Error(), "arrête le serveur") {
		t.Fatalf("running apply: %v", err)
	}
}

func TestServerUpdateRollback(t *testing.T) {
	oldExe, oldRun := serverUpdateExecutable, serverUpdateRunning
	t.Cleanup(func() {
		serverUpdateExecutable, serverUpdateRunning = oldExe, oldRun
	})
	dir := t.TempDir()
	exe := filepath.Join(dir, "f2f-server")
	if err := os.WriteFile(exe, []byte("new-server"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe+".prev", []byte("old-server"), 0700); err != nil {
		t.Fatal(err)
	}
	serverUpdateExecutable = func() (string, error) { return exe, nil }
	serverUpdateRunning = func(string) bool { return false }
	if err := rollbackServerUpdate(filepath.Join(dir, "server.json")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != "old-server" {
		t.Fatalf("rolled back %q %v", got, err)
	}
	prev, err := os.ReadFile(exe + ".prev")
	if err != nil || string(prev) != "new-server" {
		t.Fatalf("kept newer %q %v", prev, err)
	}
}

func TestRunAdminCommandUpdateNeedsSubcommand(t *testing.T) {
	handled, err := runAdminCommand([]string{"update"}, "")
	if !handled || err == nil {
		t.Fatalf("update without subcommand: handled=%v err=%v", handled, err)
	}
}

// unusedServerCommit returns a manifest commit that this test process does not carry.
func unusedServerCommit() string {
	fields := strings.Fields(version.Current())
	commit := "aaaaaaaa"
	if len(fields) > 0 && (strings.HasPrefix(fields[0], commit) || strings.HasPrefix(commit, fields[0])) {
		return "bbbbbbbb"
	}
	return commit
}

// captureStdout collects one command's printed result.
func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	callErr := fn()
	_ = w.Close()
	os.Stdout = old
	buf := make([]byte, 1024)
	n, _ := r.Read(buf)
	_ = r.Close()
	return string(buf[:n]), callErr
}
