package files

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrPaused stops a directory walk when the user pauses indexing.
var ErrPaused = errors.New("index paused")

type FileMeta struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"` // unix seconds
	// MtimeNano is local watcher metadata only; it is never put on the wire or
	// in the persisted index. Older cache rows are refreshed from the file stat.
	MtimeNano int64  `json:"-"`
	Hash      string `json:"hash"`
	Path      string `json:"path,omitempty"`
	Community string `json:"community,omitempty"`
}

// IndexDir walks a directory and returns file metadata. Hidden files are skipped.
func IndexDir(dir string) ([]FileMeta, error) {
	return IndexDirUntil(dir, nil)
}

// IndexDirUntil walks dir like IndexDir. stop is checked before each file.
// When stop returns true, the walk ends with ErrPaused and the files already seen.
func IndexDirUntil(dir string, stop func() bool) ([]FileMeta, error) {
	metas, _, err := IndexDirSkipped(dir, stop)
	return metas, err
}

// IndexDirSkipped walks dir like IndexDirUntil.
// skipped counts sensitive directories and files that were not opened.
// A file inside a skipped directory is not counted again and is not hashed.
func IndexDirSkipped(dir string, stop func() bool) ([]FileMeta, int, error) {
	// Walk reports a symlink supplied as the root as a non-directory and then
	// returns an empty, successful index. Validate the root through the same
	// no-follow checks used for individual files so a replaced or configured
	// link cannot silently turn into an empty shared index.
	guard, guardErr := NewRootGuard(dir)
	if guardErr != nil {
		return nil, 0, guardErr
	}

	var out []FileMeta
	skipped := 0
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if stop != nil && stop() {
			return ErrPaused
		}
		if err != nil {
			// A walk error means the result is not a complete index. Returning
			// it lets the caller keep the previous good index instead of
			// publishing a partial replacement.
			return err
		}
		if info.IsDir() {
			if strings.HasPrefix(info.Name(), ".") && path != dir {
				return filepath.SkipDir
			}
			// Skip before any child is opened. The share root is included:
			// a folder named secrets must not contribute its files.
			if skipDir, _ := IndexSkip(dir, path, info); skipDir {
				skipped++
				return filepath.SkipDir
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			// Walk supplies Lstat information: never follow a link or open a
			// device, socket, or FIFO while building the published index.
			return nil
		}
		if strings.HasPrefix(info.Name(), ".") {
			return nil
		}
		if _, skipFile := IndexSkip(dir, path, info); skipFile {
			skipped++
			return nil
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return relErr
		}
		hash, opened, hashErr := guard.HashRegular(rel)
		if hashErr != nil {
			return hashErr
		}
		if !os.SameFile(info, opened) || info.Size() != opened.Size() || info.ModTime().Unix() != opened.ModTime().Unix() {
			return errors.New("file changed during directory walk")
		}
		out = append(out, FileMeta{
			Name:      rel,
			Size:      opened.Size(),
			Mtime:     opened.ModTime().Unix(),
			MtimeNano: opened.ModTime().UnixNano(),
			Hash:      hash,
			Path:      path,
		})
		return nil
	})
	if err == nil {
		if guardErr := guard.Validate(); guardErr != nil {
			err = guardErr
		}
	}
	return out, skipped, err
}

// IsRegularFile reports whether path is a regular file with no symlink in any
// component. The check is anchored at the volume root and rechecks the path.
func IsRegularFile(path string) bool {
	return isRegularAbsolute(path)
}

// OpenRange opens a regular file and seeks to offset, returning a reader limited
// to length (or to EOF if length <= 0). New share-aware callers should use
// OpenRangeWithin so containment is checked against the configured root.
func OpenRange(path string, offset, length int64) (io.ReadCloser, int64, error) {
	return openRangeAbsolute(path, offset, length)
}

type limitedReadCloser struct {
	io.ReadCloser
	remain int64
}

func (l *limitedReadCloser) Read(p []byte) (int, error) {
	if l.remain <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > l.remain {
		p = p[:l.remain]
	}
	n, err := l.ReadCloser.Read(p)
	l.remain -= int64(n)
	return n, err
}
