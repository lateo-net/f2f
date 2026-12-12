package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	gitRemoteName    = "f2f-update"
	defaultGitRemote = "https://github.com/lateo-net/f2f.git"
	gitUpdateGap     = 2 * time.Minute
	gitFetchTimeout  = 2 * time.Minute
	gitBuildTimeout  = 3 * time.Minute
	gitAutoFirst     = time.Minute
	gitAutoInterval  = 6 * time.Hour
	maxGitRemoteLen  = 300
	maxGitBranchLen  = 80
	maxGitOutput     = 400
)

// gitUpdateMu allows a single update at a time. A second request is refused
// instead of starting another fetch against the same checkout.
var gitUpdateMu sync.Mutex

// gitRootLookup is findGitRoot in production. Tests replace it so a missing
// checkout can be simulated without walking into this repository.
var gitRootLookup = findGitRoot

// handleGitUpdate reads the declared remote and runs one fast-forward.
// The settings form that posts here is disabled; the handler stays so the
// same path works once that form is enabled.
func (c *Client) handleGitUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Remote string `json:"remote"`
		Branch string `json:"branch"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	msg, err := c.updateFromDeclaredGit(req.Remote, req.Branch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Write([]byte(msg))
}

// updateFromDeclaredGit stores the declared remote, then fast-forwards the
// local checkout. One update runs at a time, and a new one waits two minutes,
// including when git itself fails. The remote is saved even when this process
// has no local checkout. The page does not call this while the form is disabled.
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
	c.config.GitRemote = remote
	c.config.GitBranch = branch
	c.lastGitUpdate = time.Now()
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		return "", err
	}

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

// handleGitAuto stores the automatic-check flag. The default is off.
// Turning it on wakes the background loop; the HTTP call does not contact git.
func (c *Client) handleGitAuto(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if err := c.setGitAutoCheck(req.Enabled); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setGitAutoCheck persists the checkbox. A failed save restores the previous value.
func (c *Client) setGitAutoCheck(on bool) error {
	c.mu.Lock()
	prev := c.config.GitAutoCheck
	c.config.GitAutoCheck = on
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		c.mu.Lock()
		c.config.GitAutoCheck = prev
		c.mu.Unlock()
		return err
	}
	if on {
		c.wakeGitAuto()
	}
	return nil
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

// gitAutoLoop compares the declared branch with the local HEAD while the
// checkbox is on. The first look waits a minute so startup stays free, then
// at most every six hours. It never merges and never rebuilds.
func (c *Client) gitAutoLoop() {
	timer := time.NewTimer(gitAutoFirst)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
		case <-c.gitAutoWake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		c.runGitCheck()
		timer.Reset(gitAutoInterval)
	}
}

// runGitCheck reports whether the declared branch tip differs from HEAD.
// It does nothing while the checkbox is off, skips a second check inside two
// minutes, and leaves the worktree untouched.
func (c *Client) runGitCheck() {
	c.mu.RLock()
	on := c.config.GitAutoCheck
	remote := c.config.GitRemote
	branch := c.config.GitBranch
	tooSoon := !c.lastGitCheck.IsZero() && time.Since(c.lastGitCheck) < gitUpdateGap
	c.mu.RUnlock()
	if !on || tooSoon {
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
	c.setGitCheck(checkDeclaredGit(remote, branch))
}

// setGitCheck keeps the last comparison note for the settings page.
func (c *Client) setGitCheck(note string) {
	c.mu.Lock()
	c.gitCheckNote = note
	c.mu.Unlock()
}

// checkDeclaredGit compares the declared branch with HEAD and does not write the checkout.
func checkDeclaredGit(remote, branch string) string {
	remote, err := cleanGitRemote(remote, false)
	if err != nil {
		return err.Error()
	}
	branch, err = cleanGitBranch(branch)
	if err != nil {
		return err.Error()
	}
	root, err := gitRootLookup()
	if err != nil {
		return err.Error()
	}
	ahead, err := gitAhead(root, remote, branch, false)
	if err != nil {
		return err.Error()
	}
	if ahead {
		return "une mise à jour est disponible"
	}
	return "déjà à jour"
}

// gitAhead reports whether the remote branch tip is a different commit from HEAD.
// allowFile is for tests that point at a local directory. The worktree is not changed.
func gitAhead(root, remote, branch string, allowFile bool) (bool, error) {
	remote, err := cleanGitRemote(remote, allowFile)
	if err != nil {
		return false, err
	}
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
	local, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}
	out, err := runGit(ctx, root, allowFile, hooks, cfg.Name(), "ls-remote", remote, "refs/heads/"+branch)
	if err != nil {
		return false, err
	}
	hash, err := remoteHead(out)
	if err != nil {
		return false, err
	}
	return hash != strings.TrimSpace(local), nil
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
