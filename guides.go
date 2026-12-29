// Package guides embeds the project documentation in the client and the server.
// A checkout or an install that still has the files beside the process wins,
// so an edit is visible without a rebuild. The embedded copy is the fallback.
package guides

import (
	"embed"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// maxGuideBytes caps one guide read from disk or from the binary.
const maxGuideBytes = 1 << 20

// Files is the documentation compiled into this binary.
//
//go:embed docs/utilisateurs/*.md docs/moderateurs/*.md docs/administrateurs/*.md docs/architecture/*.md docs/developpement/*.md README.md README-FR.md README-EN.md LICENSE
var Files embed.FS

// iconPNG is docs/f2f_alt.png. It is separate from Files so the guide list
// stays markdown and LICENSE only.
//
//go:embed docs/f2f_alt.png
var iconPNG []byte

// IconPNG returns the f2f mark compiled from docs/f2f_alt.png.
// The page and the notification icon use these bytes. A theme does not replace them.
// The caller must not modify the slice.
func IconPNG() []byte {
	return iconPNG
}

// Root finds the repository from the working directory, then from the executable.
// A go run binary lives under a temporary go-build directory and is ignored,
// so the walk cannot escape that tree into an unrelated project.
func Root() (string, bool) {
	if wd, err := os.Getwd(); err == nil {
		if root, ok := findRoot(wd); ok {
			return root, true
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	if strings.Contains(filepath.ToSlash(dir), "/go-build") {
		return "", false
	}
	return findRoot(dir)
}

// findRoot walks dir and up to five parents looking for the user guide.
func findRoot(dir string) (string, bool) {
	for i := 0; i < 6; i++ {
		info, err := os.Stat(filepath.Join(dir, "docs", "utilisateurs", "USER-GUIDE.md"))
		if err == nil && !info.IsDir() {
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

// IDs lists the guides compiled into the binary, in lexical order.
func IDs() []string {
	var out []string
	fs.WalkDir(Files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if name == "LICENSE" || strings.HasSuffix(strings.ToLower(name), ".md") {
			out = append(out, name)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// Read returns one guide. A file inside the on-disk project is used when that
// project is found. Otherwise the copy compiled into the binary is used.
// id is a relative path such as docs/utilisateurs/USER-GUIDE.md or LICENSE.
func Read(id string) (string, bool) {
	cleaned, ok := cleanID(id)
	if !ok {
		return "", false
	}
	if root, found := Root(); found {
		if text, ok := readDisk(root, cleaned); ok {
			return text, true
		}
		return "", false
	}
	b, err := Files.ReadFile(cleaned)
	if err != nil || len(b) > maxGuideBytes {
		return "", false
	}
	return string(b), true
}

// cleanID keeps a relative markdown path or the root LICENSE file.
func cleanID(id string) (string, bool) {
	if id == "" || strings.ContainsRune(id, 0) {
		return "", false
	}
	cleaned := path.Clean(filepath.ToSlash(id))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	if strings.Contains(cleaned, ":") {
		return "", false
	}
	if cleaned != "LICENSE" && !strings.HasSuffix(strings.ToLower(cleaned), ".md") {
		return "", false
	}
	return cleaned, true
}

// readDisk returns id when the resolved file stays inside root.
func readDisk(root, id string) (string, bool) {
	full := filepath.Join(root, filepath.FromSlash(id))
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		realRoot = root
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxGuideBytes {
		return "", false
	}
	b, err := os.ReadFile(real)
	if err != nil {
		return "", false
	}
	return string(b), true
}
