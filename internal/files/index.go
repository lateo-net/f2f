package files

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type FileMeta struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Mtime     int64  `json:"mtime"` // unix seconds
	Hash      string `json:"hash"`
	Path      string `json:"path,omitempty"`
	Community string `json:"community,omitempty"`
}

// IndexDir walks a directory and returns file metadata (non-recursive for simplicity,
// or recursive if depth allows). Skips hidden files.
func IndexDir(dir string) ([]FileMeta, error) {
	var out []FileMeta
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // skip errors
		}
		if info.IsDir() {
			if strings.HasPrefix(info.Name(), ".") && path != dir {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(info.Name(), ".") {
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
	return out, err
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
