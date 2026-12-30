package files

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ErrPaused stops a directory walk when the user pauses indexing.
var ErrPaused = errors.New("index paused")

// MultipleLinks reports whether info is a regular file with more than one directory entry.
// Platforms that cannot see the count from Lstat return false; the opened file is checked later.
func MultipleLinks(info os.FileInfo) bool {
	return hasMultipleLinks(info)
}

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

// indexJob is one regular file collected before the parallel hash.
type indexJob struct {
	rel  string
	path string
	info os.FileInfo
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
// skipped counts sensitive paths and hard-linked files that were not indexed.
// A file inside a skipped directory is not counted again and is not hashed.
func IndexDirSkipped(dir string, stop func() bool) ([]FileMeta, int, error) {
	return IndexDirReport(dir, stop, nil)
}

// IndexDirReport walks dir and hashes the accepted files with IndexWorkers.
// hashed, when set, is called after each file whose contents were read.
func IndexDirReport(dir string, stop func() bool, hashed func(size int64)) ([]FileMeta, int, error) {
	// Walk reports a symlink supplied as the root as a non-directory and then
	// returns an empty, successful index. Validate the root through the same
	// no-follow checks used for individual files so a replaced or configured
	// link cannot silently turn into an empty shared index.
	guard, guardErr := NewRootGuard(dir)
	if guardErr != nil {
		return nil, 0, guardErr
	}

	var jobs []indexJob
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
		// A second directory entry can point outside the share. Leave that
		// file out and keep indexing the rest of the tree.
		if hasMultipleLinks(info) {
			skipped++
			return nil
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return relErr
		}
		jobs = append(jobs, indexJob{rel: rel, path: path, info: info})
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrPaused) {
			return nil, skipped, err
		}
		return nil, skipped, err
	}

	out, hashSkipped, hashErr := hashIndexJobs(guard, jobs, stop, hashed)
	skipped += hashSkipped
	if hashErr != nil {
		return out, skipped, hashErr
	}
	if guardErr := guard.Validate(); guardErr != nil {
		return nil, skipped, guardErr
	}
	return out, skipped, nil
}

// hashIndexJobs hashes collected files with a bounded worker pool.
// An unsafe path is skipped. Any other hash error fails the pass.
func hashIndexJobs(guard *RootGuard, jobs []indexJob, stop func() bool, hashed func(size int64)) ([]FileMeta, int, error) {
	if len(jobs) == 0 {
		return nil, 0, nil
	}
	workers := IndexWorkers()
	if workers > len(jobs) {
		workers = len(jobs)
	}
	if workers < 1 {
		workers = 1
	}

	in := make(chan indexJob)
	var (
		mu      sync.Mutex
		out     []FileMeta
		skipped int
		failed  error
		paused  bool
	)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range in {
				if err := waitIndexTurn(stop); err != nil {
					mu.Lock()
					paused = true
					mu.Unlock()
					continue
				}
				hash, opened, hashErr := guard.HashRegular(job.rel)
				if hashErr != nil {
					mu.Lock()
					if errors.Is(hashErr, errUnsafePath) {
						skipped++
					} else if failed == nil {
						failed = hashErr
					}
					mu.Unlock()
					continue
				}
				if !os.SameFile(job.info, opened) || job.info.Size() != opened.Size() || job.info.ModTime().Unix() != opened.ModTime().Unix() {
					mu.Lock()
					if failed == nil {
						failed = errors.New("file changed during directory walk")
					}
					mu.Unlock()
					continue
				}
				meta := FileMeta{
					Name:      job.rel,
					Size:      opened.Size(),
					Mtime:     opened.ModTime().Unix(),
					MtimeNano: opened.ModTime().UnixNano(),
					Hash:      hash,
					Path:      job.path,
				}
				mu.Lock()
				out = append(out, meta)
				mu.Unlock()
				if hashed != nil {
					hashed(opened.Size())
				}
			}
		}()
	}
	for _, job := range jobs {
		if stop != nil && stop() {
			paused = true
			break
		}
		mu.Lock()
		stopNow := paused || failed != nil
		mu.Unlock()
		if stopNow {
			break
		}
		in <- job
	}
	close(in)
	wg.Wait()
	if failed != nil {
		return nil, skipped, failed
	}
	if paused || (stop != nil && stop()) {
		return out, skipped, ErrPaused
	}
	return out, skipped, nil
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
