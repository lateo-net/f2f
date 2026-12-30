package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"f2f/internal/update"
	"f2f/internal/version"
)

const updatePolicyFile = "f2f-update-policy.json"

// updateSeqFile stores the last accepted manifest sequence per channel.
const updateSeqFile = "f2f-update-seq.json"

// storedUpdatePolicy is the last valid administrator policy for one server.
type storedUpdatePolicy struct {
	Server string        `json:"server"`
	Saved  int64         `json:"saved_at"`
	Policy update.Policy `json:"policy"`
}

// loadStoredUpdatePolicy restores the last policy for the current server.
// A file for another server is ignored.
func (c *Client) loadStoredUpdatePolicy() {
	b, err := os.ReadFile(statePath(updatePolicyFile))
	if err != nil {
		return
	}
	var stored storedUpdatePolicy
	if err := json.Unmarshal(b, &stored); err != nil {
		return
	}
	c.mu.Lock()
	server := strings.TrimRight(c.config.ServerURL, "/")
	c.mu.Unlock()
	if strings.TrimRight(stored.Server, "/") != server {
		return
	}
	if err := update.Validate(stored.Policy); err != nil {
		return
	}
	c.mu.Lock()
	c.updatePolicy = stored.Policy
	c.updatePolicyOK = true
	c.updatePolicyStale = true
	c.updatePolicyServer = server
	c.mu.Unlock()
	log.Printf("client updates: last admin policy kept for %s", server)
}

// noteUpdatePolicy stores a fresh policy from GET /v1/info.
// An invalid object leaves the previous policy in place.
// A missing object on a public server means the administrator left the
// public default in place. A LAN server without a policy stays inactive.
func (c *Client) noteUpdatePolicy(server string, raw json.RawMessage) {
	if len(raw) == 0 || string(raw) == "null" {
		c.noteAbsentUpdatePolicy(server)
		return
	}
	policy, err := update.ParsePolicy(raw)
	if err != nil {
		log.Printf("client updates: ignored policy (%v)", err)
		return
	}
	server = strings.TrimRight(server, "/")
	c.mu.Lock()
	prev := c.updatePolicy
	c.updatePolicy = policy
	c.updatePolicyOK = true
	c.updatePolicyStale = false
	c.updatePolicyServer = server
	c.mu.Unlock()
	if err := c.saveUpdatePolicy(server, policy); err != nil {
		log.Printf("client updates: save policy: %v", err)
	}
	if !sameUpdatePolicy(prev, policy) {
		log.Printf("client updates: %s", formatUpdatePolicy(policy))
	}
	c.wakeGitAuto()
}

// noteAbsentUpdatePolicy applies the public default when an Internet server
// published no client_updates object. A stored policy is replaced: a reachable
// server that published nothing did not impose a channel. A LAN server without
// a policy stays inactive.
func (c *Client) noteAbsentUpdatePolicy(server string) {
	server = strings.TrimRight(server, "/")
	if update.ServerOnLAN(server) {
		return
	}
	policy := update.DefaultPolicy(false)
	c.mu.Lock()
	prev := c.updatePolicy
	unchanged := c.updatePolicyOK && !c.updatePolicyStale && strings.TrimRight(c.updatePolicyServer, "/") == server && sameUpdatePolicy(prev, policy)
	if unchanged {
		c.mu.Unlock()
		return
	}
	c.updatePolicy = policy
	c.updatePolicyOK = true
	c.updatePolicyStale = false
	c.updatePolicyServer = server
	c.mu.Unlock()
	if err := c.saveUpdatePolicy(server, policy); err != nil {
		log.Printf("client updates: save policy: %v", err)
	}
	if !sameUpdatePolicy(prev, policy) {
		log.Printf("client updates: %s", formatUpdatePolicy(policy))
	}
	c.wakeGitAuto()
}

// saveUpdatePolicy writes the last valid policy beside the client config.
func (c *Client) saveUpdatePolicy(server string, policy update.Policy) error {
	body, err := json.MarshalIndent(storedUpdatePolicy{
		Server: server,
		Saved:  time.Now().Unix(),
		Policy: policy,
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(statePath(updatePolicyFile), body, 0600)
}

// currentUpdatePolicy returns the active policy and whether it is the last stored one.
func (c *Client) currentUpdatePolicy() (update.Policy, bool, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.updatePolicy, c.updatePolicyOK, c.updatePolicyStale
}

// effectiveUpdateBoxes applies imposed checkbox values over the local choice.
func (c *Client) effectiveUpdateBoxes() (check, install, checkLocked, installLocked bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.effectiveUpdateBoxesLocked()
}

// effectiveUpdateBoxesLocked applies imposed checkbox values. The caller holds c.mu.
func (c *Client) effectiveUpdateBoxesLocked() (check, install, checkLocked, installLocked bool) {
	check = c.config.GitAutoCheck
	install = c.config.GitAutoInstall
	if !c.updatePolicyOK {
		return check, install && check, false, false
	}
	if c.updatePolicy.AutoCheck != nil {
		check = *c.updatePolicy.AutoCheck
		checkLocked = true
	}
	if c.updatePolicy.AutoInstall != nil {
		install = *c.updatePolicy.AutoInstall
		installLocked = true
	}
	if !check {
		install = false
	}
	return check, install, checkLocked, installLocked
}

// sameUpdatePolicy reports whether two published policies carry the same values.
// Pointer fields are compared by value so a fresh probe does not look like a change.
func sameUpdatePolicy(a, b update.Policy) bool {
	if a.Enabled != b.Enabled || a.Source != b.Source || a.Channel != b.Channel || a.Forge != b.Forge || a.URL != b.URL || a.Branch != b.Branch || a.AllowHTTP != b.AllowHTTP {
		return false
	}
	return sameBoolPtr(a.AutoCheck, b.AutoCheck) && sameBoolPtr(a.AutoInstall, b.AutoInstall)
}

// sameBoolPtr compares optional booleans by value.
func sameBoolPtr(a, b *bool) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// formatUpdatePolicy is the client log line for an imposed policy.
func formatUpdatePolicy(p update.Policy) string {
	url := p.URL
	if url == "" {
		url = "none"
	}
	channel := p.Channel
	if channel == "" {
		channel = "free"
	}
	return fmt.Sprintf("source %s channel %s url %s", p.Source, channel, url)
}

// effectiveUpdatePolicy applies the user's channel when the administrator left it free.
func (c *Client) effectiveUpdatePolicy() (update.Policy, bool, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.effectiveUpdatePolicyLocked()
}

// effectiveUpdatePolicyLocked fills a free channel. The caller holds c.mu.
func (c *Client) effectiveUpdatePolicyLocked() (update.Policy, bool, bool) {
	policy := c.updatePolicy
	ok := c.updatePolicyOK
	stale := c.updatePolicyStale
	if !ok {
		return policy, false, stale
	}
	if policy.Channel == "" {
		channel := update.ChannelOrDefault(c.config.UpdateChannel)
		if policy.Source == update.SourceCustom && channel == update.ChannelDev {
			channel = update.ChannelStable
		}
		policy.Channel = channel
		if channel == update.ChannelDev && policy.Branch == "" {
			policy.Branch = update.DefaultBranch
		}
	}
	return policy, ok, stale
}

// runUpdateCheck compares the imposed source with the local build.
// A channel change sets gitCheckForce so this look ignores the two-minute gap.
func (c *Client) runUpdateCheck() {
	check, _, _, _ := c.effectiveUpdateBoxes()
	policy, ok, _ := c.effectiveUpdatePolicy()
	if !check {
		c.clearGitInstall()
		c.mu.Lock()
		c.gitCheckForce = false
		c.mu.Unlock()
		return
	}
	if !ok || !policy.Active() {
		c.setGitCheck("mises à jour inactives")
		c.mu.Lock()
		c.gitCheckForce = false
		c.mu.Unlock()
		return
	}
	c.mu.RLock()
	force := c.gitCheckForce
	tooSoon := !force && !c.lastGitCheck.IsZero() && time.Since(c.lastGitCheck) < gitUpdateGap
	lang := c.config.Language
	c.mu.RUnlock()
	if tooSoon {
		return
	}
	if !gitUpdateMu.TryLock() {
		// Keep gitCheckForce so the loop retries soon instead of waiting eight hours.
		return
	}
	defer gitUpdateMu.Unlock()
	c.mu.Lock()
	c.lastGitCheck = time.Now()
	c.gitCheckForce = false
	c.mu.Unlock()
	if policy.Channel == update.ChannelDev {
		c.runDevUpdateCheck(lang, policy)
		return
	}
	c.runBinaryUpdateCheck(policy)
}

// runDevUpdateCheck compares the imposed Git remote with the local checkout.
func (c *Client) runDevUpdateCheck(lang string, policy update.Policy) {
	remote, err := cleanDevRemote(policy)
	if err != nil {
		c.setGitCheck(err.Error())
		return
	}
	tip, err := comparePolicyGit(remote, policy.GitBranch(), policy.AllowHTTP)
	if err != nil {
		c.setGitCheck(err.Error())
		return
	}
	c.setGitCheck(formatGitCheck(lang, tip))
	c.noteGitCheckStatus(tip)
}

// runBinaryUpdateCheck reads the signed manifest and compares its commit.
func (c *Client) runBinaryUpdateCheck(policy update.Policy) {
	ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
	defer cancel()
	manifest, err := update.FetchManifest(ctx, policy)
	if err != nil {
		c.setGitCheck(err.Error())
		return
	}
	if err := c.acceptManifestSeq(policy.Channel, manifest.Seq); err != nil {
		c.setGitCheck(err.Error())
		return
	}
	if err := c.saveManifestSeq(policy.Channel, manifest.Seq); err != nil {
		log.Printf("update seq: %v", err)
	}
	local := version.Current()
	behind := !strings.HasPrefix(local, manifest.Commit) && !strings.HasPrefix(manifest.Commit, strings.Fields(local)[0])
	if !behind {
		c.setGitCheck("déjà à jour\n" + manifest.Commit + " " + manifest.Date)
		c.noteBinaryCheck(false, manifest.Commit)
		return
	}
	c.setGitCheck("mise à jour disponible\n" + manifest.Commit + " " + manifest.Date)
	c.noteBinaryCheck(true, manifest.Commit)
}

// noteBinaryCheck schedules an install when the published commit changed.
func (c *Client) noteBinaryCheck(behind bool, commit string) {
	_, install, _, _ := c.effectiveUpdateBoxes()
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := c.gitCheckStatus != commit
	c.gitCheckStatus = commit
	if !install || !behind {
		c.gitInstallAt = time.Time{}
		c.gitInstallRetry = false
		return
	}
	if !changed && !c.gitInstallRetry {
		return
	}
	if !c.gitInstallAt.IsZero() && time.Now().Before(c.gitInstallAt) {
		return
	}
	c.gitInstallAt = time.Now().Add(gitInstallDelay())
	c.gitInstallRetry = false
}

// runUpdateInstall installs from the imposed source when the timer is due.
func (c *Client) runUpdateInstall() {
	c.mu.Lock()
	due := c.gitInstallAt
	c.mu.Unlock()
	check, install, _, _ := c.effectiveUpdateBoxes()
	policy, ok, _ := c.effectiveUpdatePolicy()
	if due.IsZero() || time.Now().Before(due) || !check || !install || !ok || !policy.Active() {
		return
	}
	c.clearGitInstall()
	var msg string
	var err error
	if policy.Channel == update.ChannelDev {
		remote, cleanErr := cleanDevRemote(policy)
		if cleanErr != nil {
			err = cleanErr
		} else {
			msg, err = c.updateFromPolicyGit(remote, policy.GitBranch(), policy.AllowHTTP)
		}
	} else {
		msg, err = c.installBinaryUpdate(policy)
	}
	if err != nil {
		log.Printf("update auto install: %v", err)
		c.setGitCheck(err.Error())
		c.mu.Lock()
		c.gitInstallRetry = true
		c.mu.Unlock()
		return
	}
	log.Printf("update auto install: %s", msg)
	c.setGitCheck(msg)
}

// installBinaryUpdate downloads the signed client and writes it beside the current executable.
// The running process is left in place; the user restarts afterwards.
func (c *Client) installBinaryUpdate(policy update.Policy) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 128*time.Second)
	defer cancel()
	manifest, err := update.FetchManifest(ctx, policy)
	if err != nil {
		return "", err
	}
	if err := c.acceptManifestSeq(policy.Channel, manifest.Seq); err != nil {
		return "", err
	}
	body, err := update.FetchClient(ctx, policy, manifest, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if ephemeralDir(filepath.Dir(exe)) {
		return "", fmt.Errorf("binaire temporaire, installation refusée")
	}
	next := exe + ".next"
	if err := os.WriteFile(next, body, 0755); err != nil {
		return "", err
	}
	prev := exe + ".prev"
	_ = os.Remove(prev)
	if err := os.Rename(exe, prev); err != nil {
		// Windows keeps the running file locked. Leave the verified .next beside it.
		return "binaire vérifié écrit à côté du client. Redémarre après remplacement.", nil
	}
	if err := os.Rename(next, exe); err != nil {
		_ = os.Rename(prev, exe)
		return "", err
	}
	if err := c.saveManifestSeq(policy.Channel, manifest.Seq); err != nil {
		log.Printf("update seq: %v", err)
	}
	return "binaire mis à jour. Redémarre le client.", nil
}

// acceptManifestSeq refuses a signed manifest older than the last accepted one.
func (c *Client) acceptManifestSeq(channel string, seq int64) error {
	if seq <= 0 {
		return fmt.Errorf("séquence du manifeste refusée")
	}
	if seq < c.loadManifestSeq(channel) {
		return fmt.Errorf("manifeste trop ancien")
	}
	return nil
}

// loadManifestSeq returns the last accepted sequence for channel, or 0.
func (c *Client) loadManifestSeq(channel string) int64 {
	b, err := os.ReadFile(statePath(updateSeqFile))
	if err != nil {
		return 0
	}
	var stored map[string]int64
	if json.Unmarshal(b, &stored) != nil {
		return 0
	}
	return stored[channel]
}

// saveManifestSeq records the accepted sequence for channel.
func (c *Client) saveManifestSeq(channel string, seq int64) error {
	stored := map[string]int64{}
	if b, err := os.ReadFile(statePath(updateSeqFile)); err == nil {
		_ = json.Unmarshal(b, &stored)
	}
	if stored == nil {
		stored = map[string]int64{}
	}
	if seq > stored[channel] {
		stored[channel] = seq
	}
	b, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return os.WriteFile(statePath(updateSeqFile), b, 0600)
}

// updateUIState is the read-only settings snapshot.
func (c *Client) updateUIState() map[string]any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.updateUIStateLocked()
}

// updateUIStateLocked is the settings snapshot. The caller holds c.mu.
func (c *Client) updateUIStateLocked() map[string]any {
	admin := c.updatePolicy
	policy, ok, stale := c.effectiveUpdatePolicyLocked()
	check, install, checkLocked, installLocked := c.effectiveUpdateBoxesLocked()
	source := ""
	if policy.Source == update.SourceCustom {
		source = "custom"
	} else if policy.Source == update.SourceForge {
		source = "forge"
	}
	return map[string]any{
		"update_ready":          ok,
		"update_enabled":        ok && policy.Enabled,
		"update_active":         ok && policy.Active(),
		"update_source":         source,
		"update_channel":        policy.Channel,
		"update_channel_locked": ok && admin.Channel != "",
		"update_forge":          policy.Forge,
		"update_url":            policy.URL,
		"update_http_warn":      strings.HasPrefix(policy.URL, "http://"),
		"update_stale":          stale,
		"git_auto_check":        check,
		"git_auto_install":      install,
		"update_check_locked":   checkLocked,
		"update_install_locked": installLocked,
	}
}

// handleUpdateChannel stores the channel chosen by the user.
// The call is refused when the administrator imposed a channel.
func (c *Client) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Channel string `json:"channel"`
	}
	if err := decodeJSON(r, 256, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if err := c.setUpdateChannel(req.Channel); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setUpdateChannel persists a free channel choice.
// Custom sources cannot use dev. A locked administrator channel is refused.
// When automatic check is on, the new channel is compared at once.
func (c *Client) setUpdateChannel(channel string) error {
	channel = strings.TrimSpace(channel)
	if !update.ValidChannel(channel) {
		return fmt.Errorf("canal de mise à jour refusé")
	}
	c.mu.Lock()
	if c.updatePolicyOK && c.updatePolicy.Channel != "" {
		c.mu.Unlock()
		return fmt.Errorf("l'administrateur a fixé ce réglage")
	}
	if c.updatePolicyOK && c.updatePolicy.Source == update.SourceCustom && channel == update.ChannelDev {
		c.mu.Unlock()
		return fmt.Errorf("le canal dev demande la source forge")
	}
	prev := c.config.UpdateChannel
	c.config.UpdateChannel = channel
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		c.mu.Lock()
		c.config.UpdateChannel = prev
		c.mu.Unlock()
		return err
	}
	check, _, _, _ := c.effectiveUpdateBoxes()
	if check {
		c.mu.Lock()
		// The previous result belongs to the old channel. The two-minute gap
		// must not keep that result after the user asks for another channel.
		c.gitCheckForce = true
		c.lastGitCheck = time.Time{}
		c.gitCheckNote = ""
		c.gitCheckStatus = ""
		c.gitInstallAt = time.Time{}
		c.gitInstallRetry = false
		c.mu.Unlock()
		c.wakeGitAuto()
	}
	return nil
}
