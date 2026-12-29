package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"f2f/internal/i18n"
	"f2f/internal/update"
)

const (
	gitRemoteName     = "f2f-update"
	defaultGitRemote  = "https://github.com/lateo-net/f2f.git"
	gitUpdateGap      = 2 * time.Minute
	gitCheckRetry     = 8 * time.Second
	gitFetchTimeout   = 2 * time.Minute
	gitBuildTimeout   = 3 * time.Minute
	gitAutoFirst      = time.Minute
	gitAutoInterval   = 8 * time.Hour
	gitAutoInstallMax = 24 * time.Hour
	maxGitRemoteLen   = 300
	maxGitBranchLen   = 80
	maxGitOutput      = 400
	maxGitSubject     = 120
	gitCheckRef       = "refs/f2f-check/tip"
)

// gitUpdateMu allows a single update at a time. A second request is refused
// instead of starting another fetch against the same checkout.
var gitUpdateMu sync.Mutex

// gitRootLookup is findGitRoot in production. Tests replace it so a missing
// checkout can be simulated without walking into this repository.
var gitRootLookup = findGitRoot

// gitInstallDelay is the wait before an automatic install. Tests replace it
// so a pull can be scheduled without waiting up to a day.
var gitInstallDelay = randomGitInstallDelay

// handleGitUpdate refuses a user-declared repository.
// The community server imposes the update source, channel, and address.
func (c *Client) handleGitUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	http.Error(w, "l'administrateur fixe la source de mise à jour", http.StatusForbidden)
}

// saveDeclaredGit stores the declared remote and branch.
// A later automatic check uses these values. The checkout is left untouched.
func (c *Client) saveDeclaredGit(remote, branch string) error {
	remote, err := cleanGitRemote(remote, false)
	if err != nil {
		return err
	}
	branch, err = cleanGitBranch(branch)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.config.GitRemote = remote
	c.config.GitBranch = branch
	checkOn := c.config.GitAutoCheck
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		return err
	}
	if checkOn {
		c.wakeGitAuto()
	}
	return nil
}

// updateFromDeclaredGit fast-forwards the local checkout from the declared remote.
// One update runs at a time, and a new one waits two minutes, including when git itself fails.
// The settings button no longer calls this: only the automatic install does.
func (c *Client) updateFromDeclaredGit(remote, branch string) (string, error) {
	remote, err := cleanGitRemote(remote, false)
	if err != nil {
		return "", err
	}
	branch, err = cleanGitBranch(branch)
	if err != nil {
		return "", err
	}
	if !gitUpdateMu.TryLock() {
		return "", errors.New("une mise à jour est déjà en cours")
	}
	defer gitUpdateMu.Unlock()

	c.mu.Lock()
	if !c.lastGitUpdate.IsZero() && time.Since(c.lastGitUpdate) < gitUpdateGap {
		c.mu.Unlock()
		return "", errors.New("mise à jour trop rapprochée")
	}
	c.lastGitUpdate = time.Now()
	c.mu.Unlock()

	root, err := gitRootLookup()
	if err != nil {
		return "", err
	}
	changed, err := gitUpdate(root, remote, branch, false)
	if err != nil {
		return "", err
	}
	if !changed {
		return "déjà à jour", nil
	}
	return maybeRebuildClient(root)
}

// updateFromPolicyGit fast-forwards from an administrator Git URL.
func (c *Client) updateFromPolicyGit(remote, branch string, allowHTTP bool) (string, error) {
	branch, err := cleanGitBranch(branch)
	if err != nil {
		return "", err
	}
	if !gitUpdateMu.TryLock() {
		return "", errors.New("une mise à jour est déjà en cours")
	}
	defer gitUpdateMu.Unlock()
	c.mu.Lock()
	if !c.lastGitUpdate.IsZero() && time.Since(c.lastGitUpdate) < gitUpdateGap {
		c.mu.Unlock()
		return "", errors.New("mise à jour trop rapprochée")
	}
	c.lastGitUpdate = time.Now()
	c.mu.Unlock()
	root, err := gitRootLookup()
	if err != nil {
		return "", err
	}
	changed, err := gitUpdateTrusted(root, remote, branch, allowHTTP)
	if err != nil {
		return "", err
	}
	if !changed {
		return "déjà à jour", nil
	}
	return maybeRebuildClient(root)
}

// cleanDevRemote accepts the administrator Git URL for the dev channel.
// HTTP is allowed only when the policy says so. A LAN IP is accepted.
func cleanDevRemote(policy update.Policy) (string, error) {
	if policy.Source != update.SourceForge || policy.Channel != update.ChannelDev {
		return "", errors.New("dépôt git refusé")
	}
	if err := update.ValidateURL(policy); err != nil {
		return "", err
	}
	return policy.GitRemote(), nil
}

// cleanGitRemote accepts an https URL.
// allowFile also accepts an absolute directory, for tests only.
// The HTTP handler always passes false. git@, ssh://, file://, ext::, userinfo,
// query strings, fragments, IP hosts, and a leading dash are refused.
func cleanGitRemote(raw string, allowFile bool) (string, error) {
	remote := strings.TrimSpace(raw)
	if remote == "" || len(remote) > maxGitRemoteLen || strings.HasPrefix(remote, "-") {
		return "", errors.New("dépôt git refusé")
	}
	if strings.ContainsAny(remote, " \t'\"\\%") || strings.Contains(remote, "..") {
		return "", errors.New("dépôt git refusé")
	}
	for _, r := range remote {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("dépôt git refusé")
		}
	}
	if allowFile && filepath.IsAbs(remote) && !strings.Contains(remote, "://") {
		cleaned := filepath.Clean(remote)
		st, err := os.Stat(cleaned)
		if err != nil || !st.IsDir() {
			return "", errors.New("dépôt git refusé")
		}
		return cleaned, nil
	}
	return cleanGitHTTPS(remote)
}

// gitRemoteOrDefault keeps a valid https URL and replaces anything else
// with the GitHub repository. An empty value is the usual case on an older config.
func gitRemoteOrDefault(remote string) string {
	if _, err := cleanGitRemote(remote, false); err != nil {
		return defaultGitRemote
	}
	return remote
}

// cleanGitHTTPS keeps a public https URL with a path and nothing else.
func cleanGitHTTPS(remote string) (string, error) {
	u, err := url.Parse(remote)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" {
		return "", errors.New("dépôt git refusé")
	}
	if !validGitHost(u.Hostname()) {
		return "", errors.New("dépôt git refusé")
	}
	path := strings.TrimPrefix(u.EscapedPath(), "/")
	if !validRepoPath(path) {
		return "", errors.New("dépôt git refusé")
	}
	return remote, nil
}

// validGitHost refuses localhost, IP addresses, and names without a dot.
func validGitHost(host string) bool {
	if host == "" || strings.EqualFold(host, "localhost") || net.ParseIP(host) != nil {
		return false
	}
	if !strings.Contains(host, ".") || strings.Contains(host, "..") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.HasPrefix(host, "-") {
		return false
	}
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-':
		default:
			return false
		}
	}
	return true
}

// validRepoPath is a slash-separated path without ".." or a leading dash.
func validRepoPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.Contains(p, "//") || strings.Contains(p, "..") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || strings.HasPrefix(part, "-") {
			return false
		}
		for _, r := range part {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			default:
				return false
			}
		}
	}
	return true
}

// cleanGitBranch returns main when raw is empty.
// The branch may contain letters, digits, and . _ - /, and cannot climb with "..".
func cleanGitBranch(raw string) (string, error) {
	branch := strings.TrimSpace(raw)
	if branch == "" {
		return "main", nil
	}
	if len(branch) > maxGitBranchLen || !validRepoPath(branch) {
		return "", errors.New("branche refusée")
	}
	return branch, nil
}

// findGitRoot walks up from the working directory, then from the executable
// when that executable is not a go run temporary binary, until it finds a .git entry.
func findGitRoot() (string, error) {
	if wd, err := os.Getwd(); err == nil {
		if root, ok := gitRootFrom(wd); ok {
			return root, nil
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return "", errors.New("dépôt local introuvable")
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if ephemeralDir(filepath.Dir(exe)) {
		return "", errors.New("dépôt local introuvable")
	}
	if root, ok := gitRootFrom(filepath.Dir(exe)); ok {
		return root, nil
	}
	return "", errors.New("dépôt local introuvable")
}

// gitRootFrom reports the repository that contains start, at most eight parents up.
// A .git directory or a .git gitlink file both count.
func gitRootFrom(start string) (string, bool) {
	dir := start
	for i := 0; i < 8; i++ {
		git := filepath.Join(dir, ".git")
		if st, err := os.Stat(git); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", false
}

// gitUpdate fetches branch from remote into root and fast-forwards.
// It returns true when HEAD moved. Hooks, the ext and file protocols, and the
// global git config are not used. A dirty or diverged tree is left as it is.
// allowFile is true only in tests, so a local directory can stand in for the remote.
func gitUpdate(root, remote, branch string, allowFile bool) (bool, error) {
	remote, err := cleanGitRemote(remote, allowFile)
	if err != nil {
		return false, err
	}
	return gitUpdateClean(root, remote, branch, allowFile)
}

// gitUpdateTrusted fast-forwards from a remote already accepted by the update policy.
func gitUpdateTrusted(root, remote, branch string, allowHTTP bool) (bool, error) {
	if !allowHTTP && strings.HasPrefix(remote, "http://") {
		return false, errors.New("dépôt git refusé")
	}
	return gitUpdateClean(root, remote, branch, false)
}

// gitUpdateClean fetches and fast-forwards a remote that has already been cleaned.
func gitUpdateClean(root, remote, branch string, allowFile bool) (bool, error) {
	var err error
	branch, err = cleanGitBranch(branch)
	if err != nil {
		return false, err
	}
	if _, err := exec.LookPath("git"); err != nil {
		return false, errors.New("git introuvable")
	}
	hooks, err := os.MkdirTemp("", "f2f-hooks-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(hooks)
	cfg, err := os.CreateTemp("", "f2f-gitconfig-")
	if err != nil {
		return false, err
	}
	cfg.Close()
	defer os.Remove(cfg.Name())

	ctx, cancel := context.WithTimeout(context.Background(), gitFetchTimeout)
	defer cancel()
	if err := ensureUpdateRemote(ctx, root, remote, allowFile, hooks, cfg.Name()); err != nil {
		return false, err
	}
	status, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "status", "--porcelain")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(status) != "" {
		return false, errors.New("fast-forward impossible")
	}
	before, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}
	if _, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "fetch", "--prune", "--no-tags", "--no-recurse-submodules", gitRemoteName, branch); err != nil {
		return false, err
	}
	if _, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "merge", "--ff-only", "FETCH_HEAD"); err != nil {
		return false, errors.New("fast-forward impossible")
	}
	after, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(before) != strings.TrimSpace(after), nil
}

// ensureUpdateRemote points the f2f-update remote at remote.
// origin is never added or rewritten.
func ensureUpdateRemote(ctx context.Context, root, remote string, allowFile bool, hooks, cfg string) error {
	got, err := runGit(ctx, root, allowFile, hooks, cfg, "remote", "get-url", gitRemoteName)
	if err != nil {
		_, err = runGit(ctx, root, allowFile, hooks, cfg, "remote", "add", gitRemoteName, remote)
		return err
	}
	if strings.TrimSpace(got) == remote {
		return nil
	}
	_, err = runGit(ctx, root, allowFile, hooks, cfg, "remote", "set-url", gitRemoteName, remote)
	return err
}

// runGit executes git in dir with a locked-down environment.
// allowFile omits protocol.file.allow=never so a test can fetch a local path.
// On failure the git text is shortened; it is never passed through a shell.
func runGit(ctx context.Context, dir string, allowFile bool, hooks, cfg string, args ...string) (string, error) {
	prefix := []string{
		"-c", "core.hooksPath=" + hooks,
		"-c", "protocol.ext.allow=never",
		"-c", "credential.helper=",
	}
	if !allowFile {
		prefix = append(prefix, "-c", "protocol.file.allow=never")
	}
	cmd := exec.CommandContext(ctx, "git", append(prefix, args...)...)
	cmd.Dir = dir
	cmd.Env = gitEnv(cfg)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errors.New("mise à jour impossible")
		}
		msg := trimGitOutput(stdout.String() + " " + stderr.String())
		if msg == "" {
			msg = "mise à jour impossible"
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// gitEnv keeps PATH and HOME and points git at an empty config file,
// so a user's insteadOf rewrite cannot turn the remote into another command.
func gitEnv(configFile string) []string {
	home := os.Getenv("HOME")
	if home == "" {
		home = os.TempDir()
	}
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + configFile,
		"GIT_CONFIG_SYSTEM=" + configFile,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=true",
		"LC_ALL=C",
		"LANG=C",
	}
}

// trimGitOutput shortens a git error to a single line of at most 400 runes.
func trimGitOutput(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= maxGitOutput {
		return s
	}
	return string([]rune(s)[:maxGitOutput])
}

// maybeRebuildClient compiles ./cmd/client over the current executable.
// A go run binary is left untouched. The process is not restarted.
func maybeRebuildClient(root string) (string, error) {
	exe, err := os.Executable()
	if err != nil || ephemeralDir(filepath.Dir(exe)) {
		return "sources mises à jour. Redémarre le client pour les prendre en compte.", nil
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if ephemeralDir(filepath.Dir(exe)) {
		return "sources mises à jour. Redémarre le client pour les prendre en compte.", nil
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		return "", errors.New("go introuvable pour reconstruire le client")
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitBuildTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBin, "build", "-o", exe, "./cmd/client")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		msg := trimGitOutput(buf.String())
		if msg == "" {
			msg = "reconstruction impossible"
		}
		return "", fmt.Errorf("reconstruction impossible: %s", msg)
	}
	return "sources mises à jour et binaire reconstruit. Redémarre le client.", nil
}

// handleGitAuto stores the automatic-check and automatic-install flags.
// Install stays off unless the check is on. The HTTP call does not contact git.
func (c *Client) handleGitAuto(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
		Install *bool `json:"install"`
	}
	if err := decodeJSON(r, 256, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if req.Enabled == nil && req.Install == nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if err := c.setGitAuto(req.Enabled, req.Install); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setGitAuto persists the check and install flags.
// Turning the check off also turns install off. Turning install on while the
// check is off is refused. A failed save restores the previous values.
func (c *Client) setGitAuto(check, install *bool) error {
	_, _, checkLocked, installLocked := c.effectiveUpdateBoxes()
	if check != nil && checkLocked || install != nil && installLocked {
		return errors.New("l'administrateur a fixé ce réglage")
	}
	c.mu.Lock()
	prevCheck, prevInstall := c.config.GitAutoCheck, c.config.GitAutoInstall
	if check != nil {
		c.config.GitAutoCheck = *check
	}
	if install != nil {
		c.config.GitAutoInstall = *install
	}
	if !c.config.GitAutoCheck {
		c.config.GitAutoInstall = false
		c.gitInstallAt = time.Time{}
		c.gitInstallRetry = false
	}
	if install != nil && *install && !c.config.GitAutoCheck {
		c.config.GitAutoCheck = prevCheck
		c.config.GitAutoInstall = prevInstall
		c.mu.Unlock()
		return errors.New("l'installation automatique demande la vérification automatique")
	}
	on := c.config.GitAutoCheck
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		c.mu.Lock()
		c.config.GitAutoCheck = prevCheck
		c.config.GitAutoInstall = prevInstall
		c.mu.Unlock()
		return err
	}
	if on {
		c.wakeGitAuto()
	}
	return nil
}

// setGitAutoCheck persists the automatic-check flag and leaves install unchanged
// unless the check is turned off.
func (c *Client) setGitAutoCheck(on bool) error {
	return c.setGitAuto(&on, nil)
}

// nextGitCheckWait keeps the eight-hour cadence, unless a channel change
// still waits for the check that is already running.
func (c *Client) nextGitCheckWait() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.gitCheckForce {
		return gitCheckRetry
	}
	return gitAutoInterval
}

// wakeGitAuto asks the background loop to compare the declared repository.
// A full buffer means a check is already queued, so the extra wake is dropped.
func (c *Client) wakeGitAuto() {
	if c.gitAutoWake == nil {
		return
	}
	select {
	case c.gitAutoWake <- struct{}{}:
	default:
	}
}

// gitAutoLoop compares the imposed update source while the check box is on.
// The first look waits a minute so startup stays free, then at most every
// eight hours. A status change can schedule an install within the following
// 24 hours when automatic install is on.
func (c *Client) gitAutoLoop() {
	checkTimer := time.NewTimer(gitAutoFirst)
	defer checkTimer.Stop()
	installTimer := time.NewTimer(gitAutoInstallMax)
	if !installTimer.Stop() {
		select {
		case <-installTimer.C:
		default:
		}
	}
	defer installTimer.Stop()
	for {
		select {
		case <-checkTimer.C:
			c.runUpdateCheck()
			checkTimer.Reset(c.nextGitCheckWait())
		case <-c.gitAutoWake:
			if !checkTimer.Stop() {
				select {
				case <-checkTimer.C:
				default:
				}
			}
			c.runUpdateCheck()
			checkTimer.Reset(c.nextGitCheckWait())
		case <-installTimer.C:
			c.runUpdateInstall()
		}
		c.armGitInstall(installTimer)
	}
}

// armGitInstall points the install timer at the scheduled pull, or stops it.
func (c *Client) armGitInstall(timer *time.Timer) {
	c.mu.Lock()
	due := c.gitInstallAt
	c.mu.Unlock()
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	if due.IsZero() {
		return
	}
	wait := time.Until(due)
	if wait < 0 {
		wait = 0
	}
	timer.Reset(wait)
}

// runGitCheck reports whether the declared branch tip differs from HEAD.
// It does nothing while the checkbox is off, skips a second check inside two
// minutes, and leaves the worktree untouched. A changed result can schedule
// an automatic install.
func (c *Client) runGitCheck() {
	c.mu.RLock()
	on := c.config.GitAutoCheck
	remote := c.config.GitRemote
	branch := c.config.GitBranch
	lang := c.config.Language
	tooSoon := !c.lastGitCheck.IsZero() && time.Since(c.lastGitCheck) < gitUpdateGap
	c.mu.RUnlock()
	if !on {
		c.clearGitInstall()
		return
	}
	if tooSoon {
		return
	}
	if strings.TrimSpace(remote) == "" {
		c.setGitCheck("aucun dépôt déclaré")
		return
	}
	if !gitUpdateMu.TryLock() {
		return
	}
	defer gitUpdateMu.Unlock()
	c.mu.Lock()
	c.lastGitCheck = time.Now()
	c.mu.Unlock()
	tip, err := compareDeclaredGit(remote, branch)
	if err != nil {
		c.setGitCheck(err.Error())
		return
	}
	c.setGitCheck(formatGitCheck(lang, tip))
	c.noteGitCheckStatus(tip)
}

// noteGitCheckStatus schedules a pull when the check result changes and the
// local branch is strictly behind. A later check retries only after a failed install.
func (c *Client) noteGitCheckStatus(tip gitTip) {
	key := gitCheckKey(tip)
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := c.gitCheckStatus != key
	c.gitCheckStatus = key
	behind := tip.Behind > 0 && tip.Ahead == 0
	check, install, _, _ := c.effectiveUpdateBoxesLocked()
	if !check || !install || !behind {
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

// gitCheckKey is the status compared from one check to the next.
func gitCheckKey(tip gitTip) string {
	return fmt.Sprintf("%d/%d/%s/%s", tip.Ahead, tip.Behind, tip.Local, tip.Remote)
}

// clearGitInstall drops a pending automatic pull.
func (c *Client) clearGitInstall() {
	c.mu.Lock()
	c.gitInstallAt = time.Time{}
	c.gitInstallRetry = false
	c.mu.Unlock()
}

// runGitAutoInstall fast-forwards the declared branch when the scheduled time
// has come and both automatic options are still on.
func (c *Client) runGitAutoInstall() {
	c.mu.Lock()
	due := c.gitInstallAt
	checkOn := c.config.GitAutoCheck
	installOn := c.config.GitAutoInstall
	remote := c.config.GitRemote
	branch := c.config.GitBranch
	c.mu.Unlock()
	if due.IsZero() || time.Now().Before(due) || !checkOn || !installOn {
		return
	}
	c.clearGitInstall()
	msg, err := c.updateFromDeclaredGit(remote, branch)
	if err != nil {
		log.Printf("git auto install: %v", err)
		c.setGitCheck(err.Error())
		c.mu.Lock()
		c.gitInstallRetry = true
		c.mu.Unlock()
		return
	}
	log.Printf("git auto install: %s", msg)
	c.setGitCheck(msg)
}

// randomGitInstallDelay picks a wait inside the 24 hours that follow a status change.
func randomGitInstallDelay() time.Duration {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return gitAutoInstallMax
	}
	n := binary.BigEndian.Uint64(b[:])
	return time.Duration(n % uint64(gitAutoInstallMax+1))
}

// setGitCheck keeps the last comparison note for the settings page.
func (c *Client) setGitCheck(note string) {
	c.mu.Lock()
	c.gitCheckNote = note
	c.mu.Unlock()
}

// gitTip is the ahead/behind count and the two latest subjects.
// Ahead is how many local commits the remote does not have.
// Behind is how many remote commits the local branch does not have.
type gitTip struct {
	Ahead  int
	Behind int
	Local  string
	Remote string
}

// compareDeclaredGit compares the declared branch with HEAD and does not write the checkout.
func compareDeclaredGit(remote, branch string) (gitTip, error) {
	remote, err := cleanGitRemote(remote, false)
	if err != nil {
		return gitTip{}, err
	}
	branch, err = cleanGitBranch(branch)
	if err != nil {
		return gitTip{}, err
	}
	root, err := gitRootLookup()
	if err != nil {
		return gitTip{}, err
	}
	return compareGit(root, remote, branch, false)
}

// comparePolicyGit compares an administrator Git URL that has already been validated.
func comparePolicyGit(remote, branch string, allowHTTP bool) (gitTip, error) {
	branch, err := cleanGitBranch(branch)
	if err != nil {
		return gitTip{}, err
	}
	root, err := gitRootLookup()
	if err != nil {
		return gitTip{}, err
	}
	return compareGitAllowHTTP(root, remote, branch, allowHTTP)
}

// checkDeclaredGit compares the declared branch with HEAD and does not write the checkout.
func checkDeclaredGit(lang, remote, branch string) string {
	tip, err := compareDeclaredGit(remote, branch)
	if err != nil {
		return err.Error()
	}
	return formatGitCheck(lang, tip)
}

// formatGitCheck builds the settings note: at most three lines.
// The first line is the count. The next lines are the commit subjects.
// When both sides are the same commit, one subject line is enough.
func formatGitCheck(lang string, tip gitTip) string {
	local := gitSubject(lang, tip.Local)
	remote := gitSubject(lang, tip.Remote)
	if tip.Ahead == 0 && tip.Behind == 0 {
		return i18n.T(lang, "git_check_same") + "\n" + strings.ReplaceAll(i18n.T(lang, "git_check_last"), "{msg}", local)
	}
	var status string
	switch {
	case tip.Ahead > 0 && tip.Behind > 0:
		status = strings.ReplaceAll(i18n.T(lang, "git_check_both"), "{ahead}", strconv.Itoa(tip.Ahead))
		status = strings.ReplaceAll(status, "{behind}", strconv.Itoa(tip.Behind))
	case tip.Behind > 0:
		status = strings.ReplaceAll(i18n.T(lang, "git_check_behind"), "{n}", strconv.Itoa(tip.Behind))
	default:
		status = strings.ReplaceAll(i18n.T(lang, "git_check_ahead"), "{n}", strconv.Itoa(tip.Ahead))
	}
	localLine := strings.ReplaceAll(i18n.T(lang, "git_check_local"), "{msg}", local)
	remoteLine := strings.ReplaceAll(i18n.T(lang, "git_check_remote"), "{msg}", remote)
	return status + "\n" + localLine + "\n" + remoteLine
}

// gitSubject keeps a commit subject on one short line.
// A newline or a control character must not add a fourth line to the note.
func gitSubject(lang, subject string) string {
	subject = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, subject)
	subject = strings.Join(strings.Fields(subject), " ")
	if subject == "" {
		return i18n.T(lang, "git_check_nomsg")
	}
	if utf8.RuneCountInString(subject) <= maxGitSubject {
		return subject
	}
	return string([]rune(subject)[:maxGitSubject-1]) + "…"
}

// gitAhead reports whether the remote branch tip is a different commit from HEAD.
// allowFile is for tests that point at a local directory. The worktree is not changed.
func gitAhead(root, remote, branch string, allowFile bool) (bool, error) {
	tip, err := compareGit(root, remote, branch, allowFile)
	if err != nil {
		return false, err
	}
	return tip.Ahead > 0 || tip.Behind > 0, nil
}

// compareGitAllowHTTP compares a remote already accepted by the update policy.
// HTTP is refused unless the administrator allowed it.
func compareGitAllowHTTP(root, remote, branch string, allowHTTP bool) (gitTip, error) {
	if !allowHTTP && strings.HasPrefix(remote, "http://") {
		return gitTip{}, errors.New("dépôt git refusé")
	}
	return compareGitClean(root, remote, branch, false)
}

// compareGit counts commits on each side and reads the latest subject.
// Identical tips stop after ls-remote. A different tip is fetched into
// refs/f2f-check/tip, then that ref is deleted. FETCH_HEAD, origin, HEAD,
// and the worktree are left as they were.
func compareGit(root, remote, branch string, allowFile bool) (gitTip, error) {
	remote, err := cleanGitRemote(remote, allowFile)
	if err != nil {
		return gitTip{}, err
	}
	return compareGitClean(root, remote, branch, allowFile)
}

// compareGitClean compares a remote that has already been cleaned.
func compareGitClean(root, remote, branch string, allowFile bool) (gitTip, error) {
	var err error
	branch, err = cleanGitBranch(branch)
	if err != nil {
		return gitTip{}, err
	}
	if _, err := exec.LookPath("git"); err != nil {
		return gitTip{}, errors.New("git introuvable")
	}
	hooks, err := os.MkdirTemp("", "f2f-hooks-")
	if err != nil {
		return gitTip{}, err
	}
	defer os.RemoveAll(hooks)
	cfg, err := os.CreateTemp("", "f2f-gitconfig-")
	if err != nil {
		return gitTip{}, err
	}
	cfg.Close()
	defer os.Remove(cfg.Name())

	ctx, cancel := context.WithTimeout(context.Background(), gitFetchTimeout)
	defer cancel()
	local, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "rev-parse", "HEAD")
	if err != nil {
		return gitTip{}, err
	}
	if !isGitHash(local) {
		return gitTip{}, errors.New("mise à jour impossible")
	}
	out, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "ls-remote", remote, "refs/heads/"+branch)
	if err != nil {
		return gitTip{}, err
	}
	hash, err := remoteHead(out)
	if err != nil {
		return gitTip{}, err
	}
	localSubject, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "log", "-1", "--format=%s", local)
	if err != nil {
		return gitTip{}, err
	}
	if hash == local {
		return gitTip{Local: localSubject, Remote: localSubject}, nil
	}
	// The destination ref is fixed. The branch name only selects what to download.
	if _, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "fetch", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", remote, "refs/heads/"+branch+":"+gitCheckRef); err != nil {
		deleteGitCheckRef(root, allowFile, hooks, cfg.Name())
		return gitTip{}, err
	}
	defer deleteGitCheckRef(root, allowFile, hooks, cfg.Name())
	behindText, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "rev-list", "--count", local+".."+hash)
	if err != nil {
		return gitTip{}, err
	}
	aheadText, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "rev-list", "--count", hash+".."+local)
	if err != nil {
		return gitTip{}, err
	}
	behind, err := strconv.Atoi(behindText)
	if err != nil {
		return gitTip{}, errors.New("mise à jour impossible")
	}
	ahead, err := strconv.Atoi(aheadText)
	if err != nil {
		return gitTip{}, errors.New("mise à jour impossible")
	}
	remoteSubject, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "log", "-1", "--format=%s", hash)
	if err != nil {
		return gitTip{}, err
	}
	return gitTip{Ahead: ahead, Behind: behind, Local: localSubject, Remote: remoteSubject}, nil
}

// deleteGitCheckRef removes the temporary tip used to count commits.
// A missing ref is ignored. A fresh context is used so a timed-out fetch
// still gets cleaned up.
func deleteGitCheckRef(root string, allowFile bool, hooks, cfg string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, _ = runGit(ctx, root, allowFile, hooks, cfg, "update-ref", "-d", gitCheckRef)
}

// remoteHead reads the first hash from git ls-remote output.
func remoteHead(out string) (string, error) {
	fields := strings.Fields(out)
	if len(fields) == 0 || !isGitHash(fields[0]) {
		return "", errors.New("branche introuvable")
	}
	return fields[0], nil
}

// isGitHash accepts a SHA-1 or SHA-256 object name, which is all ls-remote prints.
func isGitHash(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f':
		default:
			return false
		}
	}
	return true
}
