package files

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrPaused stops a directory walk when the user pauses indexing.
var ErrPaused = errors.New("index paused")

type FileMeta struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Mtime     int64  `json:"mtime"` // unix seconds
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
	var out []FileMeta
	skipped := 0
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if stop != nil && stop() {
			return ErrPaused
		}
		if err != nil {
			return nil // skip errors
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
		if strings.HasPrefix(info.Name(), ".") {
			return nil
		}
		if _, skipFile := IndexSkip(dir, path, info); skipFile {
			skipped++
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		out = append(out, FileMeta{
			Name:  rel,
			Size:  info.Size(),
			Mtime: info.ModTime().Unix(),
			Hash:  hex.EncodeToString(h.Sum(nil)),
			Path:  path,
		})
		return nil
	})
	return out, skipped, err
}

// OpenRange opens a file and seeks to offset, returning a reader limited to length
// (or to EOF if length <= 0).
func OpenRange(path string, offset, length int64) (io.ReadCloser, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			f.Close()
			return nil, 0, err
		}
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	remain := info.Size() - offset
	if length > 0 && length < remain {
		remain = length
	}
	return &limitedReadCloser{f, remain}, remain, nil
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
