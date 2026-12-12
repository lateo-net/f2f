package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// errShareRefused is a hard block: the folder must not be published.
// The HTTP body is the word "refused"; the page shows the translated sentence.
var errShareRefused = errors.New("refused")

// errShareConfirm means the path is the whole account. Sharing it is allowed
// only after an explicit confirmation, because the index skips hidden names
// (so ~/.ssh and ~/.config/f2f stay out) but every other file would be offered.
// The HTTP body is the word "confirm".
var errShareConfirm = errors.New("confirm")

// unixSensitiveRoots are system trees. A share of one of them, or of a folder
// inside one of them, publishes host files that are not the user's documents.
// A path inside the account is decided first, so a home under /var or /tmp
// (tests use a temporary home) is not caught by this list.
// /run stays on the list. This user's removable disks under /run/media/<account>
// are allowed afterwards: that is where a USB stick is mounted.
var unixSensitiveRoots = []string{
	"/etc", "/boot", "/root", "/proc", "/sys", "/dev", "/run",
	"/usr", "/bin", "/sbin", "/lib", "/lib64", "/opt", "/snap",
	"/System", "/private", "/var", "/tmp",
}

// classifyShare returns the cleaned absolute path to store, or errShareRefused
// / errShareConfirm. Symlinks are resolved, so a link to /etc is refused.
// The account itself needs confirm. The configuration directory is refused
// even though its name starts with a dot: sharing ~/.config directly would
// still index f2f-config.json, which is not a hidden file.
func classifyShare(raw string) (string, error) {
	p := filepath.Clean(strings.TrimSpace(raw))
	if p == "" || !filepath.IsAbs(p) || isVolumeRoot(p) {
		return "", errShareRefused
	}
	// A shortcut that points outside its own folder is not the folder the user picked.
	// The real USB directory under /run/media/<account> stays allowed; the shortcut to it does not.
	if shareSymlinkEscapes(p) {
		return "", errShareRefused
	}
	p = resolveExisting(p)
	if isVolumeRoot(p) {
		return "", errShareRefused
	}
	home := resolvedHome()
	// A home pointed at / or /home would turn the allow-list into the whole machine.
	personal := home != "" && !isVolumeRoot(home) && !isAccountParent(home)
	cfg := resolvedConfigDir()
	if cfg != "" && shareHitsConfig(p, cfg, home) {
		return "", errShareRefused
	}
	if personal && samePath(p, home) {
		return p, errShareConfirm
	}
	// Inside the account, before the system-tree check: /var/home/user/docs stays allowed.
	if personal && pathWithin(p, home) {
		return p, nil
	}
	// The real mount, after a shortcut that leaves its folder has already been refused.
	if personal && isUserRemovable(p, home) {
		return p, nil
	}
	if isSensitiveShare(p) || isAccountParent(p) || isOtherAccount(p, home) {
		return "", errShareRefused
	}
	return p, nil
}

// shareHitsConfig reports whether p is the configuration directory, a folder
// inside it, or an ancestor of it. The account itself is the exception:
// hidden directories are not indexed, so the key file is not offered from there.
func shareHitsConfig(p, cfg, home string) bool {
	if samePath(p, cfg) || pathWithin(p, cfg) {
		return true
	}
	if home != "" && samePath(p, home) {
		return false
	}
	return pathWithin(cfg, p)
}

// resolvedHome is the account directory with symlinks resolved. Empty if unknown.
func resolvedHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	home = strings.TrimSpace(home)
	if home == "" {
		return ""
	}
	return resolveExisting(filepath.Clean(home))
}

// resolvedConfigDir is the f2f state directory (key and community secrets).
func resolvedConfigDir() string {
	cfg, err := dataDir()
	if err != nil {
		return ""
	}
	return resolveExisting(filepath.Clean(cfg))
}

// pathWithin reports whether child is strictly inside parent.
func pathWithin(child, parent string) bool {
	if child == "" || parent == "" || samePath(child, parent) {
		return false
	}
	sep := string(os.PathSeparator)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.HasPrefix(strings.ToLower(child), strings.ToLower(parent)+sep)
	}
	return strings.HasPrefix(child, parent+sep)
}

// samePath compares cleaned paths. Windows and macOS ignore case.
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// isVolumeRoot is the filesystem or drive root (/ or C:\).
func isVolumeRoot(p string) bool {
	return p != "" && filepath.Dir(p) == p
}

// isAccountParent is /home, /Users, or a drive's \Users: one share would
// cover every account on the machine, not only this one.
func isAccountParent(p string) bool {
	if p == "" {
		return false
	}
	base := filepath.Base(p)
	if !strings.EqualFold(base, "home") && !strings.EqualFold(base, "Users") {
		return false
	}
	return isVolumeRoot(filepath.Dir(p))
}

// isOtherAccount is another person's directory under /home or /Users.
func isOtherAccount(p, home string) bool {
	if p == "" || home == "" || samePath(p, home) || pathWithin(p, home) {
		return false
	}
	parent := filepath.Dir(home)
	if !isAccountParent(parent) {
		return false
	}
	return pathWithin(p, parent)
}

// shareSymlinkEscapes reports whether a component of p is a shortcut to a path
// outside the folder that contains the shortcut. A link at the root, such as
// /home pointing at /var/home, stays inside / and is not an escape. A link in
// the account that points at a USB disk, or at /etc, leaves its folder and is.
func shareSymlinkEscapes(p string) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	cur := string(os.PathSeparator)
	rest := strings.TrimPrefix(filepath.Clean(p), string(os.PathSeparator))
	if rest == "" || rest == "." {
		return false
	}
	for _, part := range strings.Split(rest, string(os.PathSeparator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return false
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		target, err := os.Readlink(cur)
		if err != nil {
			return true
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(cur), target)
		}
		target = filepath.Clean(target)
		parent := filepath.Dir(cur)
		if samePath(target, parent) || pathWithin(target, parent) {
			continue
		}
		return true
	}
	return false
}

// isUserRemovable reports whether p is this account's removable-media directory
// or a folder on a disk mounted there. Other accounts' disks, and the rest of
// /run, stay out. home is the resolved account directory.
func isUserRemovable(p, home string) bool {
	if runtime.GOOS == "windows" || p == "" || home == "" {
		return false
	}
	user := filepath.Base(home)
	if user == "" || user == "." || user == string(os.PathSeparator) {
		return false
	}
	root := filepath.Join("/run/media", user)
	return samePath(p, root) || pathWithin(p, root)
}

// isSensitiveShare reports whether p is a system tree or lies inside one.
func isSensitiveShare(p string) bool {
	if runtime.GOOS == "windows" {
		return windowsSensitive(p)
	}
	for _, root := range unixSensitiveRoots {
		if samePath(p, root) || pathWithin(p, root) {
			return true
		}
	}
	return false
}

// windowsSensitive blocks the Windows directory, Program Files, and ProgramData.
func windowsSensitive(p string) bool {
	var roots []string
	for _, key := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramData"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			roots = append(roots, filepath.Clean(v))
		}
	}
	vol := filepath.VolumeName(p)
	if vol != "" {
		roots = append(roots,
			vol+`\Windows`,
			vol+`\Program Files`,
			vol+`\Program Files (x86)`,
			vol+`\ProgramData`,
		)
	}
	for _, root := range roots {
		if samePath(p, root) || pathWithin(p, root) {
			return true
		}
	}
	return false
}
