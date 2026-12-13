package version

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFormatVersionChecksTheThreeFields checks the commit, the date, and the tree state.
func TestFormatVersionChecksTheThreeFields(t *testing.T) {
	got := formatVersion("ABCDEF123456", "2026-12-13", "DIRTY")
	if got != "abcdef123456 2026-12-13 dirty" {
		t.Fatalf("format: %q", got)
	}
	if got := formatVersion("nope", "yesterday", "maybe"); got != "unknown unknown unknown" {
		t.Fatalf("rejected: %q", got)
	}
}

// TestClipDropsControlsAndCapsTheLength checks a claimed version before it is logged.
func TestClipDropsControlsAndCapsTheLength(t *testing.T) {
	if got := Clip("abc\n123"); got != "abc123" {
		t.Fatalf("newline: %q", got)
	}
	if got := Clip("   "); got != "unknown" {
		t.Fatalf("blank: %q", got)
	}
	long := strings.Repeat("a", 90)
	if got := Clip(long); len([]rune(got)) != maxRunes {
		t.Fatalf("len %d", len([]rune(got)))
	}
}

// TestCurrentPrefersTheBuildStamp checks that -X values win over a git checkout.
func TestCurrentPrefersTheBuildStamp(t *testing.T) {
	prevC, prevD, prevT := commit, builtDate, tree
	t.Cleanup(func() {
		commit, builtDate, tree = prevC, prevD, prevT
	})
	commit, builtDate, tree = "0123456789ab", "2026-12-13", "clean"
	if got := Current(); got != "0123456789ab 2026-12-13 clean" {
		t.Fatalf("stamp: %q", got)
	}
}

// TestReadGitAtReportsDirty checks a real commit, then a modified worktree.
func TestReadGitAtReportsDirty(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2026-12-13T10:00:00+01:00", "GIT_COMMITTER_DATE=2026-12-13T10:00:00+01:00")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", args, err, out)
		}
	}
	run("init")
	run("config", "user.email", "t@example.com")
	run("config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "a.txt")
	run("commit", "-m", "one")
	commitID, date, state := readGitAt(dir)
	if !commitRE.MatchString(commitID) || date != "2026-12-13" || state != "clean" {
		t.Fatalf("clean: %q %q %q", commitID, date, state)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("b\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, state = readGitAt(dir)
	if state != "dirty" {
		t.Fatalf("dirty: %q", state)
	}
}
