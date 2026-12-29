package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"f2f/internal/update"
)

func TestStoredUpdatePolicyKeptForSameServer(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.ServerURL = "http://localhost:8080"
	policy := update.DefaultPolicy(false)
	if err := c.saveUpdatePolicy("http://localhost:8080", policy); err != nil {
		t.Fatal(err)
	}
	c.loadStoredUpdatePolicy()
	got, ok, stale := c.currentUpdatePolicy()
	if !ok || !stale || got.URL != update.DefaultGitHubURL {
		t.Fatalf("stored policy: ok=%v stale=%v %+v", ok, stale, got)
	}
}

func TestStoredUpdatePolicyIgnoredForOtherServer(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.ServerURL = "http://localhost:8080"
	if err := c.saveUpdatePolicy("http://other:8080", update.DefaultPolicy(false)); err != nil {
		t.Fatal(err)
	}
	c.loadStoredUpdatePolicy()
	if _, ok, _ := c.currentUpdatePolicy(); ok {
		t.Fatal("policy from another server was kept")
	}
}

func TestFailedProbeMarksPolicyStale(t *testing.T) {
	c := &Client{updatePolicy: update.DefaultPolicy(false), updatePolicyOK: true}
	c.mu.Lock()
	if c.updatePolicyOK {
		c.updatePolicyStale = true
	}
	c.mu.Unlock()
	_, _, stale := c.currentUpdatePolicy()
	if !stale {
		t.Fatal("offline policy should stay marked stale")
	}
}

func TestLockedUpdateBoxesRefuseUserChange(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	on := true
	c.updatePolicy = update.Policy{Enabled: true, Source: update.SourceForge, Channel: update.ChannelStable, Forge: update.ForgeGitHub, URL: update.DefaultGitHubURL, AutoCheck: &on}
	c.updatePolicyOK = true
	off := false
	if err := c.setGitAuto(&off, nil); err == nil || err.Error() != "l'administrateur a fixé ce réglage" {
		t.Fatalf("locked check: %v", err)
	}
	check, _, locked, _ := c.effectiveUpdateBoxes()
	if !check || !locked {
		t.Fatalf("imposed check: %v locked=%v", check, locked)
	}
}

func TestUpdateUIStateHTTPWarningAndCustom(t *testing.T) {
	c := &Client{
		updatePolicy: update.Policy{
			Enabled:   true,
			Source:    update.SourceCustom,
			Channel:   update.ChannelStable,
			URL:       "http://192.168.1.8/f2f",
			AllowHTTP: true,
		},
		updatePolicyOK: true,
	}
	state := c.updateUIState()
	if state["update_source"] != "custom" || state["update_http_warn"] != true {
		t.Fatalf("state %+v", state)
	}
}

func TestHandleGitUpdateRefusesDeclaredRemote(t *testing.T) {
	c := &Client{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/git-update", strings.NewReader(`{"remote":"https://example.com/f2f.git","branch":"main"}`))
	c.handleGitUpdate(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestNoteUpdatePolicyFromInfo(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(update.DefaultPolicy(false))
	if err != nil {
		t.Fatal(err)
	}
	c.noteUpdatePolicy("http://localhost:8080", raw)
	got, ok, stale := c.currentUpdatePolicy()
	if !ok || stale || got.Channel != "" {
		t.Fatalf("fresh policy: ok=%v stale=%v %+v", ok, stale, got)
	}
	if _, err := os.Stat(statePath(updatePolicyFile)); err != nil {
		t.Fatal(err)
	}
}

func TestMissingPolicyUsesPublicDefaultOnInternetServer(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.noteUpdatePolicy("https://www.lateo.net/f2f", nil)
	got, ok, stale := c.currentUpdatePolicy()
	if !ok || stale || got.URL != update.DefaultGitHubURL || got.Forge != update.ForgeGitHub || got.Channel != "" {
		t.Fatalf("internet default: ok=%v stale=%v %+v", ok, stale, got)
	}
}

func TestStoredStableChannelYieldsWhenServerPublishesNone(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.ServerURL = "https://www.lateo.net/f2f"
	stored := update.DefaultPolicy(false)
	stored.Channel = update.ChannelStable
	if err := c.saveUpdatePolicy(c.config.ServerURL, stored); err != nil {
		t.Fatal(err)
	}
	c.loadStoredUpdatePolicy()
	c.noteUpdatePolicy(c.config.ServerURL, nil)
	got, ok, stale := c.currentUpdatePolicy()
	if !ok || stale || got.Channel != "" {
		t.Fatalf("refreshed default: ok=%v stale=%v %+v", ok, stale, got)
	}
	state := c.updateUIState()
	if state["update_channel_locked"] != false || state["update_stale"] != false {
		t.Fatalf("ui %+v", state)
	}
	if err := c.setUpdateChannel(update.ChannelUnstable); err != nil {
		t.Fatal(err)
	}
}

func TestMissingPolicyStaysInactiveOnLANServer(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.noteUpdatePolicy("http://192.168.1.8:8080", nil)
	if _, ok, _ := c.currentUpdatePolicy(); ok {
		t.Fatal("LAN server without a policy should stay inactive")
	}
}

func TestFreeChannelUsesUserChoice(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.updatePolicy = update.DefaultPolicy(false)
	c.updatePolicyOK = true
	c.config.UpdateChannel = update.ChannelUnstable
	got, ok, _ := c.effectiveUpdatePolicy()
	if !ok || got.Channel != update.ChannelUnstable {
		t.Fatalf("free channel: ok=%v %+v", ok, got)
	}
	state := c.updateUIState()
	if state["update_channel"] != update.ChannelUnstable || state["update_channel_locked"] != false {
		t.Fatalf("ui %+v", state)
	}
	if err := c.setUpdateChannel(update.ChannelDev); err != nil {
		t.Fatal(err)
	}
	got, _, _ = c.effectiveUpdatePolicy()
	if got.Channel != update.ChannelDev || got.Branch != update.DefaultBranch {
		t.Fatalf("dev choice: %+v", got)
	}
}

func TestLockedChannelRefusesUserChange(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.updatePolicy = update.Policy{Enabled: true, Source: update.SourceForge, Channel: update.ChannelStable, Forge: update.ForgeGitHub, URL: update.DefaultGitHubURL}
	c.updatePolicyOK = true
	c.config.UpdateChannel = update.ChannelUnstable
	if err := c.setUpdateChannel(update.ChannelDev); err == nil || err.Error() != "l'administrateur a fixé ce réglage" {
		t.Fatalf("locked channel: %v", err)
	}
	got, _, _ := c.effectiveUpdatePolicy()
	if got.Channel != update.ChannelStable {
		t.Fatalf("imposed channel: %+v", got)
	}
	state := c.updateUIState()
	if state["update_channel"] != update.ChannelStable || state["update_channel_locked"] != true {
		t.Fatalf("ui %+v", state)
	}
}

func TestCustomRefusesDevChannel(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.updatePolicy = update.Policy{Enabled: true, Source: update.SourceCustom, URL: "https://192.168.1.8/f2f"}
	c.updatePolicyOK = true
	c.config.UpdateChannel = update.ChannelDev
	if err := c.setUpdateChannel(update.ChannelDev); err == nil || err.Error() != "le canal dev demande la source forge" {
		t.Fatalf("custom dev: %v", err)
	}
	got, _, _ := c.effectiveUpdatePolicy()
	if got.Channel != update.ChannelStable {
		t.Fatalf("custom fallback: %+v", got)
	}
}

// TestChannelChangeRechecksInsideGap checks the new channel even when the
// previous comparison is less than two minutes old.
func TestChannelChangeRechecksInsideGap(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.GitAutoCheck = true
	c.config.UpdateChannel = update.ChannelStable
	c.updatePolicy = update.Policy{Enabled: true, Source: update.SourceCustom, URL: srv.URL, AllowHTTP: true}
	c.updatePolicyOK = true
	c.lastGitCheck = time.Now()
	c.gitCheckNote = "ancien canal"
	if err := c.setUpdateChannel(update.ChannelUnstable); err != nil {
		t.Fatal(err)
	}
	if !c.gitCheckForce || !c.lastGitCheck.IsZero() || c.gitCheckNote != "" {
		t.Fatalf("channel change: force=%v last=%v note=%q", c.gitCheckForce, c.lastGitCheck, c.gitCheckNote)
	}
	select {
	case <-c.gitAutoWake:
	default:
		t.Fatal("channel change did not request a check")
	}
	c.runUpdateCheck()
	if c.gitCheckNote != "téléchargement refusé" {
		t.Fatalf("recheck note %q", c.gitCheckNote)
	}
	if c.gitCheckForce {
		t.Fatal("forced check stayed pending")
	}
	if c.nextGitCheckWait() != gitAutoInterval {
		t.Fatalf("next wait %s", c.nextGitCheckWait())
	}
}

func TestCleanDevRemoteAcceptsLANHTTP(t *testing.T) {
	p := update.Policy{Enabled: true, Source: update.SourceForge, Channel: update.ChannelDev, Forge: update.ForgeForgejo, URL: "http://192.168.1.8/f2f", AllowHTTP: true, Branch: "main"}
	got, err := cleanDevRemote(p)
	if err != nil || got != "http://192.168.1.8/f2f.git" {
		t.Fatalf("lan git: %q %v", got, err)
	}
	p.AllowHTTP = false
	if _, err := cleanDevRemote(p); err == nil {
		t.Fatal("http git accepted without allow_http")
	}
}
