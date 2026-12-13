package version

// The version string is three fields separated by a space:
// short commit id, commit date (YYYY-MM-DD), and clean or dirty.
// A binary built by scripts/build.sh or CI carries the three fields in
// commit, builtDate, and tree. go run leaves them empty and reads git
// when the checkout is visible. The result is a hint for the logs, not a
// proof of which program is running.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Header is the response header that carries the server version.
// It is set only after the server has accepted the client.
const Header = "X-F2f-Version"

// maxRunes caps a version before it is written to a log line.
const maxRunes = 80

// commit, builtDate, and tree are set with -X at build time.
// Empty means this process was not stamped and may read git instead.
var (
	commit    string
	builtDate string
	tree      string
)

var (
	commitRE  = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	dateRE    = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	gitOnce   sync.Once
	gitCached string
)

// Current is this program's version: commit, date, then clean or dirty.
func Current() string {
	if commit != "" || builtDate != "" || tree != "" {
		return formatVersion(commit, builtDate, tree)
	}
	gitOnce.Do(func() {
		c, d, t := readGit()
		gitCached = formatVersion(c, d, t)
	})
	return gitCached
}

// formatVersion keeps only a commit id, an ISO date, and clean or dirty.
// Anything else becomes the word unknown, so a log line stays one line.
func formatVersion(commitID, date, state string) string {
	commitID = strings.TrimSpace(strings.ToLower(commitID))
	date = strings.TrimSpace(date)
	state = strings.TrimSpace(strings.ToLower(state))
	if !commitRE.MatchString(commitID) {
		commitID = "unknown"
	}
	if !dateRE.MatchString(date) {
		date = "unknown"
	}
	switch state {
	case "clean", "dirty":
	default:
		state = "unknown"
	}
	return commitID + " " + date + " " + state
}

// Clip makes a client-claimed version safe to log.
// Control characters are removed, the text is cut at maxRunes, and an empty
// claim becomes unknown. The shape is not checked: the server only displays it.
func Clip(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxRunes {
		s = string([]rune(s)[:maxRunes])
	}
	if s == "" {
		return "unknown"
	}
	return s
}

// readGit reports the checkout that contains the working directory or the
// executable. A missing git tool or checkout returns empty fields.
func readGit() (commitID, date, state string) {
	root := findRepo(os.Getwd)
	if root == "" {
		root = findRepo(func() (string, error) {
			exe, err := os.Executable()
			if err != nil {
				return "", err
			}
			return filepath.Dir(exe), nil
		})
	}
	if root == "" {
		return "", "", ""
	}
	return readGitAt(root)
}

// findRepo walks up from start, at most a few levels, looking for a .git entry.
func findRepo(start func() (string, error)) string {
	dir, err := start()
	if err != nil || dir == "" {
		return ""
	}
	for i := 0; i < 8; i++ {
		st, err := os.Stat(filepath.Join(dir, ".git"))
		if err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// readGitAt runs git in dir. The commit id is twelve hex digits when git agrees.
func readGitAt(dir string) (commitID, date, state string) {
	if _, err := exec.LookPath("git"); err != nil {
		return "", "", ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	commitID, ok := gitOutput(ctx, dir, "rev-parse", "--short=12", "HEAD")
	if !ok {
		return "", "", ""
	}
	date, _ = gitOutput(ctx, dir, "log", "-1", "--format=%cs")
	out, ok := gitOutput(ctx, dir, "status", "--porcelain")
	if !ok {
		return commitID, date, ""
	}
	if strings.TrimSpace(out) == "" {
		return commitID, date, "clean"
	}
	return commitID, date, "dirty"
}

// gitOutput returns the trimmed stdout of one git command.
// ok is false when git cannot be run or exits with an error.
func gitOutput(ctx context.Context, dir string, args ...string) (string, bool) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}
