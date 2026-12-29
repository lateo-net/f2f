package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestCleanGitRemoteAndBranch checks the remote and branch filters.
func TestCleanGitRemoteAndBranch(t *testing.T) {
	okRemote := []string{
		"https://example.com/f2f.git",
		"https://example.com:8443/user/f2f.git",
		defaultGitRemote,
	}
	for _, raw := range okRemote {
		got, err := cleanGitRemote(raw, false)
		if err != nil || got != raw {
			t.Fatalf("%q -> %q, %v", raw, got, err)
		}
	}
	badRemote := []string{
		"",
		"-https://example.com/a.git",
		"file:///tmp/x",
		"ext::sh",
		"https://user:pass@example.com/a.git",
		"https://example.com/a.git?x=1",
		"https://example.com/a.git#frag",
		"http://example.com/a.git",
		"git@github.com:lateo-net/f2f.git",
		"ssh://git@github.com/user/a.git",
		"git@localhost:user/a.git",
		"git@127.0.0.1:user/a.git",
		"https://127.0.0.1/a.git",
		"https://example.com/../../etc/passwd",
		"git@github.com:../../x",
		"https://example.com/%2e%2e/a.git",
	}
	for _, raw := range badRemote {
		if _, err := cleanGitRemote(raw, false); err == nil || err.Error() != "dépôt git refusé" {
			t.Fatalf("%q: %v", raw, err)
		}
	}
	if _, err := cleanGitRemote("file:///tmp/x", true); err == nil {
		t.Fatal("file:// stays refused when tests allow a local path")
	}

	branch, err := cleanGitBranch("  ")
	if err != nil || branch != "main" {
		t.Fatalf("empty branch: %q %v", branch, err)
	}
	branch, err = cleanGitBranch("release/1.2")
	if err != nil || branch != "release/1.2" {
		t.Fatalf("branch: %q %v", branch, err)
	}
	for _, raw := range []string{"-main", "../x", "feat/../x", "has space", "branch:name", strings.Repeat("a", 81)} {
		if _, err := cleanGitBranch(raw); err == nil || err.Error() != "branche refusée" {
			t.Fatalf("%q: %v", raw, err)
		}
	}
}

// TestGitRootFromStopsAtTheGitEntry checks the walk used to find the checkout.
func TestGitRootFromStopsAtTheGitEntry(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(deep, 0700); err != nil {
		t.Fatal(err)
	}
	got, ok := gitRootFrom(deep)
	if !ok || got != root {
		t.Fatalf("got %s ok=%v", got, ok)
	}
	if _, ok := gitRootFrom(t.TempDir()); ok {
		t.Fatal("a directory without .git is not a checkout")
	}

	link := t.TempDir()
	if err := os.WriteFile(filepath.Join(link, ".git"), []byte("gitdir: /nowhere\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, ok = gitRootFrom(link)
	if !ok || got != link {
		t.Fatalf("gitlink: %s ok=%v", got, ok)
	}

	far := root
	for i := 0; i < 9; i++ {
		far = filepath.Join(far, "x")
	}
	if err := os.MkdirAll(far, 0700); err != nil {
		t.Fatal(err)
	}
	if _, ok := gitRootFrom(far); ok {
		t.Fatal("the walk stops after eight parents")
	}
}

// TestGitUpdateFastForward pulls one new commit, then reports that nothing changed.
func TestGitUpdateFastForward(t *testing.T) {
	origin, work := gitPair(t)
	if err := os.WriteFile(filepath.Join(origin, "hello.txt"), []byte("v2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, origin, "add", "hello.txt")
	gitTest(t, origin, "commit", "-m", "v2")

	changed, err := gitUpdate(work, origin, "main", true)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	body, err := os.ReadFile(filepath.Join(work, "hello.txt"))
	if err != nil || string(body) != "v2\n" {
		t.Fatalf("body %q err %v", body, err)
	}
	changed, err = gitUpdate(work, origin, "", true)
	if err != nil || changed {
		t.Fatalf("second update changed=%v err=%v", changed, err)
	}
}

// TestGitUpdateRefusesDirtyTree leaves a modified file in place.
func TestGitUpdateRefusesDirtyTree(t *testing.T) {
	origin, work := gitPair(t)
	if err := os.WriteFile(filepath.Join(work, "hello.txt"), []byte("dirty\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(origin, "hello.txt"), []byte("v2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, origin, "add", "hello.txt")
	gitTest(t, origin, "commit", "-m", "v2")

	changed, err := gitUpdate(work, origin, "main", true)
	if changed || err == nil || err.Error() != "fast-forward impossible" {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	body, err := os.ReadFile(filepath.Join(work, "hello.txt"))
	if err != nil || string(body) != "dirty\n" {
		t.Fatalf("body %q err %v", body, err)
	}
}

// TestDeclaredGitSavedWithoutCheckout stores the remote when no checkout is found.
func TestDeclaredGitSavedWithoutCheckout(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	prev := gitRootLookup
	gitRootLookup = func() (string, error) {
		return "", errors.New("dépôt local introuvable")
	}
	t.Cleanup(func() { gitRootLookup = prev })

	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.updateFromDeclaredGit("file:///tmp/x", "main"); err == nil || err.Error() != "dépôt git refusé" {
		t.Fatal(err)
	}
	if err := c.saveDeclaredGit("https://example.com/f2f.git", ""); err != nil {
		t.Fatal(err)
	}
	again, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := again.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if again.config.GitRemote != "https://example.com/f2f.git" || again.config.GitBranch != "main" {
		t.Fatalf("remote %q branch %q", again.config.GitRemote, again.config.GitBranch)
	}
	msg, err := c.updateFromDeclaredGit("https://example.com/f2f.git", "main")
	if msg != "" || err == nil || err.Error() != "dépôt local introuvable" {
		t.Fatalf("msg=%q err=%v", msg, err)
	}
	if _, err := c.updateFromDeclaredGit("https://example.com/f2f.git", "main"); err == nil || err.Error() != "mise à jour trop rapprochée" {
		t.Fatal(err)
	}
}

// TestGitAheadLeavesTheWorktree checks that a comparison does not fast-forward.
func TestGitAheadLeavesTheWorktree(t *testing.T) {
	origin, work := gitPair(t)
	ahead, err := gitAhead(work, origin, "main", true)
	if err != nil || ahead {
		t.Fatalf("ahead=%v err=%v", ahead, err)
	}
	if err := os.WriteFile(filepath.Join(origin, "hello.txt"), []byte("v2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, origin, "add", "hello.txt")
	gitTest(t, origin, "commit", "-m", "v2")
	ahead, err = gitAhead(work, origin, "main", true)
	if err != nil || !ahead {
		t.Fatalf("ahead=%v err=%v", ahead, err)
	}
	body, err := os.ReadFile(filepath.Join(work, "hello.txt"))
	if err != nil || string(body) != "v1\n" {
		t.Fatalf("body %q err %v", body, err)
	}
}

// TestGitCompareNote checks the three-line summary and that the checkout stays put.
func TestGitCompareNote(t *testing.T) {
	if !strings.Contains(homePage, "#git-status { white-space: pre-line; }") {
		t.Fatal("the git note should keep its line breaks")
	}
	same := formatGitCheck("fr_FR", gitTip{Local: "v1\nencore", Remote: "v1\nencore"})
	if strings.Count(same, "\n") != 1 || !strings.Contains(same, "Déjà à jour.") || !strings.Contains(same, "Dernier commit : v1 encore") {
		t.Fatalf("same: %q", same)
	}
	behind := formatGitCheck("en_US", gitTip{Behind: 2, Local: "", Remote: "remote"})
	if strings.Count(behind, "\n") != 2 || !strings.Contains(behind, "2 commit(s) behind") || !strings.Contains(behind, "Local: (no message)") || !strings.Contains(behind, "Remote: remote") {
		t.Fatalf("behind: %q", behind)
	}
	if n := utf8.RuneCountInString(gitSubject("fr_FR", strings.Repeat("a", 200))); n != maxGitSubject {
		t.Fatalf("subject len %d", n)
	}

	origin, work := gitPair(t)
	head := gitOutput(t, work, "rev-parse", "HEAD")
	fetchBefore, _ := os.ReadFile(filepath.Join(work, ".git", "FETCH_HEAD"))
	tip, err := compareGit(work, origin, "main", true)
	if err != nil || tip.Ahead != 0 || tip.Behind != 0 || tip.Local != "v1" {
		t.Fatalf("tip=%+v err=%v", tip, err)
	}
	assertGitUntouched(t, work, head, fetchBefore)

	if err := os.WriteFile(filepath.Join(origin, "hello.txt"), []byte("v2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, origin, "add", "hello.txt")
	gitTest(t, origin, "commit", "-m", "v2")
	tip, err = compareGit(work, origin, "main", true)
	if err != nil || tip.Ahead != 0 || tip.Behind != 1 || tip.Local != "v1" || tip.Remote != "v2" {
		t.Fatalf("tip=%+v err=%v", tip, err)
	}
	note := formatGitCheck("fr_FR", tip)
	if strings.Count(note, "\n") != 2 || !strings.Contains(note, "En retard de 1 commit(s)") || !strings.Contains(note, "Local : v1") || !strings.Contains(note, "Distant : v2") {
		t.Fatalf("note %q", note)
	}
	body, err := os.ReadFile(filepath.Join(work, "hello.txt"))
	if err != nil || string(body) != "v1\n" {
		t.Fatalf("body %q err %v", body, err)
	}
	assertGitUntouched(t, work, head, fetchBefore)

	gitTest(t, work, "commit", "--allow-empty", "-m", "chez moi")
	head = gitOutput(t, work, "rev-parse", "HEAD")
	tip, err = compareGit(work, origin, "main", true)
	if err != nil || tip.Ahead != 1 || tip.Behind != 1 || tip.Local != "chez moi" || tip.Remote != "v2" {
		t.Fatalf("diverged tip=%+v err=%v", tip, err)
	}
	both := formatGitCheck("fr_FR", tip)
	if strings.Count(both, "\n") != 2 || !strings.Contains(both, "En avance de 1 commit(s) et en retard de 1 commit(s)") {
		t.Fatalf("both %q", both)
	}
	assertGitUntouched(t, work, head, fetchBefore)
}

// assertGitUntouched checks that a comparison did not move HEAD, FETCH_HEAD, origin, or the temporary ref.
func assertGitUntouched(t *testing.T, work, head string, fetchBefore []byte) {
	t.Helper()
	if gitOutput(t, work, "rev-parse", "HEAD") != head {
		t.Fatal("HEAD moved")
	}
	if gitOutput(t, work, "remote") != "origin" {
		t.Fatal("a remote was added")
	}
	fetchAfter, _ := os.ReadFile(filepath.Join(work, ".git", "FETCH_HEAD"))
	if string(fetchAfter) != string(fetchBefore) {
		t.Fatal("FETCH_HEAD changed")
	}
	cmd := exec.Command("git", "show-ref", "--verify", "--quiet", gitCheckRef)
	cmd.Dir = work
	if err := cmd.Run(); err == nil {
		t.Fatal("the temporary ref was left behind")
	}
}

// gitOutput returns trimmed git stdout.
func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// TestGitAutoCheckOffByDefault stores the checkbox only after it is turned on.
func TestGitAutoCheckOffByDefault(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if c.config.GitAutoCheck {
		t.Fatal("automatic check should be off")
	}
	if err := c.setGitAutoCheck(true); err != nil {
		t.Fatal(err)
	}
	again, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := again.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if !again.config.GitAutoCheck {
		t.Fatal("checkbox was not saved")
	}
	if err := again.setGitAutoCheck(false); err != nil {
		t.Fatal(err)
	}
	third, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := third.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if third.config.GitAutoCheck {
		t.Fatal("checkbox stayed on")
	}
}

// TestGitAutoInstallDependsOnCheck keeps install off unless automatic check is on.
func TestGitAutoInstallDependsOnCheck(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if c.config.GitAutoInstall {
		t.Fatal("automatic install should be off")
	}
	on := true
	if err := c.setGitAuto(nil, &on); err == nil || err.Error() != "l'installation automatique demande la vérification automatique" {
		t.Fatalf("install without check: %v", err)
	}
	if err := c.setGitAutoCheck(true); err != nil {
		t.Fatal(err)
	}
	if err := c.setGitAuto(nil, &on); err != nil {
		t.Fatal(err)
	}
	if !c.config.GitAutoInstall {
		t.Fatal("install was not saved")
	}
	if err := c.setGitAutoCheck(false); err != nil {
		t.Fatal(err)
	}
	if c.config.GitAutoCheck || c.config.GitAutoInstall {
		t.Fatal("turning the check off should turn install off")
	}
	again, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := again.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if again.config.GitAutoInstall {
		t.Fatal("install stayed on after reload")
	}
}

// TestGitCheckChangeSchedulesInstall waits up to 24 hours after the check status changes.
func TestGitCheckChangeSchedulesInstall(t *testing.T) {
	prev := gitInstallDelay
	gitInstallDelay = func() time.Duration { return 3 * time.Hour }
	t.Cleanup(func() { gitInstallDelay = prev })

	c := &Client{config: Config{GitAutoCheck: true, GitAutoInstall: true}}
	c.noteGitCheckStatus(gitTip{Behind: 1, Local: "v1", Remote: "v2"})
	if c.gitInstallAt.IsZero() {
		t.Fatal("a new behind status should schedule an install")
	}
	wait := time.Until(c.gitInstallAt)
	if wait < 2*time.Hour || wait > 3*time.Hour+time.Minute {
		t.Fatalf("wait %s", wait)
	}
	due := c.gitInstallAt
	c.noteGitCheckStatus(gitTip{Behind: 1, Local: "v1", Remote: "v2"})
	if !c.gitInstallAt.Equal(due) {
		t.Fatal("an unchanged status should keep the same schedule")
	}
	c.noteGitCheckStatus(gitTip{Local: "v2", Remote: "v2"})
	if !c.gitInstallAt.IsZero() {
		t.Fatal("an up-to-date status should cancel the install")
	}
	c.config.GitAutoInstall = false
	c.noteGitCheckStatus(gitTip{Behind: 2, Local: "v2", Remote: "v3"})
	if !c.gitInstallAt.IsZero() {
		t.Fatal("install stays off when the box is off")
	}
	if d := randomGitInstallDelay(); d < 0 || d > gitAutoInstallMax {
		t.Fatalf("delay %s", d)
	}
}

// TestGitSettingsFormSavesOnly checks the read-only update markup and install under check.
func TestGitSettingsFormSavesOnly(t *testing.T) {
	for _, needle := range []string{
		`id="git-auto-install"`,
		`data-t="git_auto_install"`,
		`data-t="git_title"`,
		`id="update-source"`,
		`id="update-channel"`,
		`id="update-channel-select"`,
		`/update-channel`,
		`id="update-url"`,
		`id="update-http"`,
		`id="update-stale"`,
		`data-t="update_source_label"`,
		`data-t="update_channel_label"`,
		`data-t="update_url_label"`,
		`T.update_status_label`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing %s", needle)
		}
	}
	if strings.Contains(homePage, `id="form-git"`) || strings.Contains(homePage, `id="git-remote"`) {
		t.Fatal("the repository form should stay out of the settings")
	}
	check := strings.Index(homePage, `id="git-auto"`)
	install := strings.Index(homePage, `id="git-auto-install"`)
	if check < 0 || install < check {
		t.Fatal("install should sit under the automatic check")
	}
}

// TestGitRemoteDefaultsToGitHub replaces an empty or ssh address and keeps a valid https one.
func TestGitRemoteDefaultsToGitHub(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if c.config.GitRemote != defaultGitRemote {
		t.Fatalf("default %q", c.config.GitRemote)
	}
	c.mu.Lock()
	c.config.GitRemote = "git@github.com:lateo-net/f2f.git"
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		t.Fatal(err)
	}
	if err := c.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if c.config.GitRemote != defaultGitRemote {
		t.Fatalf("ssh kept: %q", c.config.GitRemote)
	}
	c.mu.Lock()
	c.config.GitRemote = "https://example.com/other.git"
	c.mu.Unlock()
	if err := c.saveConfig(); err != nil {
		t.Fatal(err)
	}
	if err := c.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if c.config.GitRemote != "https://example.com/other.git" {
		t.Fatalf("https rewritten: %q", c.config.GitRemote)
	}
}

// gitPair builds an origin with one commit and a clone of it.
func gitPair(t *testing.T) (origin, work string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git absent")
	}
	origin = t.TempDir()
	work = t.TempDir()
	gitTest(t, origin, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(origin, "hello.txt"), []byte("v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, origin, "add", "hello.txt")
	gitTest(t, origin, "commit", "-m", "v1")
	gitTest(t, work, "clone", origin, ".")
	return origin, work
}

// gitTest runs git with a fixed author and an empty global config.
func gitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=f2f",
		"GIT_AUTHOR_EMAIL=f2f@example.com",
		"GIT_COMMITTER_NAME=f2f",
		"GIT_COMMITTER_EMAIL=f2f@example.com",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+cfg,
		"GIT_CONFIG_SYSTEM="+cfg,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
