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

var errUnsafePath = errors.New("unsafe file path")
var errUploadCanceled = errors.New("upload canceled")

// UnsafePath reports whether err is a no-follow or hard-link refusal.
// Callers skip that file and keep indexing the rest of the share.
func UnsafePath(err error) bool {
	return errors.Is(err, errUnsafePath)
}

// hashReadBuffer is the read size used while hashing one shared file.
const hashReadBuffer = 256 << 10

// relativeName validates a canonical path relative to a share root.
// Absolute paths, parent components, and non-canonical spellings are refused.
func relativeName(name string) (string, error) {
	if name == "" || filepath.IsAbs(name) {
		return "", errUnsafePath
	}
	clean := filepath.Clean(name)
	if clean == "." || clean == ".." || clean != name || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", errUnsafePath
	}
	return clean, nil
}

// absoluteParts splits an absolute path into a filesystem root and a relative name.
// It is used only to anchor the no-follow checks at the volume root.
func absoluteParts(path string) (string, string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", "", err
	}
	root := filepath.VolumeName(abs) + string(os.PathSeparator)
	if root == "" {
		root = string(os.PathSeparator)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", "", err
	}
	return root, rel, nil
}

// openRootSecure opens root without following a symlink in any of its components.
// The opened Root pins the directory where the operating system supports it, and
// the identity checks reject replacement while the root is being opened.
func openRootSecure(root string) (*os.Root, error) {
	fsRoot, rel, err := absoluteParts(root)
	if err != nil {
		return nil, err
	}
	base, err := os.OpenRoot(fsRoot)
	if err != nil {
		return nil, err
	}
	var opened *os.Root
	ok := false
	defer func() {
		_ = base.Close()
		if !ok && opened != nil {
			_ = opened.Close()
		}
	}()

	var expected []os.FileInfo
	if rel == "." {
		info, statErr := base.Stat(".")
		if statErr != nil {
			return nil, statErr
		}
		expected = append(expected, info)
	} else {
		current := ""
		for _, part := range strings.Split(rel, string(os.PathSeparator)) {
			if part == "" || part == "." || part == ".." {
				return nil, errUnsafePath
			}
			current = filepath.Join(current, part)
			info, statErr := base.Lstat(current)
			if statErr != nil {
				return nil, statErr
			}
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return nil, errUnsafePath
			}
			expected = append(expected, info)
		}
	}

	opened, err = base.OpenRoot(rel)
	if err != nil {
		return nil, err
	}
	openedInfo, err := opened.Stat(".")
	if err != nil {
		return nil, err
	}
	if len(expected) == 0 || !os.SameFile(expected[len(expected)-1], openedInfo) {
		return nil, errUnsafePath
	}

	// Recheck every component after opening. A renamed or replaced parent must
	// not turn this Root into a different directory between the checks.
	if rel != "." {
		current := ""
		for i, part := range strings.Split(rel, string(os.PathSeparator)) {
			current = filepath.Join(current, part)
			info, statErr := base.Lstat(current)
			if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || !os.SameFile(expected[i], info) {
				return nil, errUnsafePath
			}
		}
	}
	ok = true
	return opened, nil
}

// ValidateDir verifies that root and every component below the volume root are
// real directories, not symlinks, and that the opened root is the one inspected.
// It is used before directory walks, whose path-based API cannot anchor itself
// to the configured root.
func ValidateDir(root string) error {
	handle, err := openRootSecure(root)
	if err != nil {
		return err
	}
	return handle.Close()
}

// openRegular opens name below root, rejects every symlink component, and
// verifies that the opened file is the same regular file inspected before and
// after the open. The returned metadata comes from the opened descriptor.
func openRegular(root, name string) (*os.File, os.FileInfo, error) {
	return openRegularChecked(root, name, nil)
}

// openRegularChecked is openRegular with an optional root identity captured
// before a walk. If the configured root is replaced, the open fails closed.
func openRegularChecked(root, name string, expectedRoot os.FileInfo) (*os.File, os.FileInfo, error) {
	rel, err := relativeName(name)
	if err != nil {
		return nil, nil, err
	}
	rootHandle, err := openRootSecure(root)
	if err != nil {
		return nil, nil, err
	}
	var file *os.File
	ok := false
	defer func() {
		_ = rootHandle.Close()
		if !ok && file != nil {
			_ = file.Close()
		}
	}()
	if expectedRoot != nil {
		currentRoot, statErr := rootHandle.Stat(".")
		if statErr != nil {
			return nil, nil, statErr
		}
		if !os.SameFile(expectedRoot, currentRoot) {
			return nil, nil, errUnsafePath
		}
	}

	parts := strings.Split(rel, string(os.PathSeparator))
	current := ""
	expected := make([]os.FileInfo, 0, len(parts))
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, nil, errUnsafePath
		}
		current = filepath.Join(current, part)
		info, statErr := rootHandle.Lstat(current)
		if statErr != nil {
			return nil, nil, statErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, nil, errUnsafePath
		}
		if i < len(parts)-1 && !info.IsDir() {
			return nil, nil, errUnsafePath
		}
		if i == len(parts)-1 && (!info.Mode().IsRegular() || hasMultipleLinks(info)) {
			return nil, nil, errUnsafePath
		}
		expected = append(expected, info)
	}

	file, err = rootHandle.Open(rel)
	if err != nil {
		return nil, nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !opened.Mode().IsRegular() || fileHasMultipleLinks(file, opened) || !os.SameFile(expected[len(expected)-1], opened) {
		return nil, nil, errUnsafePath
	}

	current = ""
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, statErr := rootHandle.Lstat(current)
		if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !os.SameFile(expected[i], info) {
			return nil, nil, errUnsafePath
		}
		if i < len(parts)-1 && !info.IsDir() {
			return nil, nil, errUnsafePath
		}
		if i == len(parts)-1 && (!info.Mode().IsRegular() || fileHasMultipleLinks(file, info) || hasMultipleLinks(info) || !os.SameFile(opened, info)) {
			return nil, nil, errUnsafePath
		}
	}
	ok = true
	return file, opened, nil
}

// RegularFileInfo verifies a share-relative regular file and returns metadata
// from its opened descriptor. It does not hash or read the file contents.
func RegularFileInfo(root, name string) (os.FileInfo, error) {
	return regularFileInfoChecked(root, name, nil)
}

// regularFileInfoChecked is RegularFileInfo with an optional root identity.
func regularFileInfoChecked(root, name string, expectedRoot os.FileInfo) (os.FileInfo, error) {
	file, info, err := openRegularChecked(root, name, expectedRoot)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	return info, nil
}

// HashRegular hashes a share-relative regular file without following symlinks.
// Metadata is taken from the same descriptor and rechecked after reading so a
// replacement cannot mix link metadata with target contents.
func HashRegular(root, name string) (string, os.FileInfo, error) {
	return hashRegularChecked(root, name, nil)
}

// hashRegularChecked is HashRegular with an optional root identity captured
// before a directory walk.
func hashRegularChecked(root, name string, expectedRoot os.FileInfo) (string, os.FileInfo, error) {
	file, before, err := openRegularChecked(root, name, expectedRoot)
	if err != nil {
		return "", nil, err
	}
	h := sha256.New()
	_, copyErr := io.CopyBuffer(h, file, make([]byte, hashReadBuffer))
	after, statErr := file.Stat()
	closeErr := file.Close()
	if copyErr != nil {
		return "", nil, copyErr
	}
	if statErr != nil {
		return "", nil, statErr
	}
	if closeErr != nil {
		return "", nil, closeErr
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return "", nil, errors.New("file changed while hashing")
	}
	// Reopen the share-relative path after reading as well. The descriptor
	// proves what was hashed; this second check proves that the published name
	// still resolves to that same regular file and metadata.
	current, recheckErr := regularFileInfoChecked(root, name, expectedRoot)
	if recheckErr != nil {
		return "", nil, recheckErr
	}
	if !os.SameFile(after, current) || current.Size() != after.Size() || !current.ModTime().Equal(after.ModTime()) {
		return "", nil, errors.New("file changed while hashing")
	}
	return hex.EncodeToString(h.Sum(nil)), after, nil
}

// OpenRangeWithin opens a regular file below root and returns a bounded reader.
// Unlike a path-only Lstat check, it also rejects symlinked parent directories.
func OpenRangeWithin(root, name string, offset, length int64) (io.ReadCloser, int64, error) {
	return openRangeWithin(root, name, offset, length, 0, 0, "", false, nil)
}

// OpenRangeWithinExact opens a file only when its opened descriptor still has
// the size, modification time, and content hash queued with the request. The
// hash is verified from the same descriptor before any byte is returned, so a
// same-size replacement with a preserved timestamp cannot be sent under an old
// index entry. The path is checked again after hashing.
func OpenRangeWithinExact(root, name string, offset, length, size, mtime int64, hash string) (io.ReadCloser, int64, error) {
	return openRangeWithin(root, name, offset, length, size, mtime, hash, true, nil)
}

// OpenRangeWithinExactWithCancel is OpenRangeWithinExact with a cancellation
// check during content verification. The callback is polled before opening and
// between descriptor reads, so retiring an upload interrupts an obsolete full
// file hash instead of allowing repeated GET requests to amplify hashing work.
func OpenRangeWithinExactWithCancel(root, name string, offset, length, size, mtime int64, hash string, canceled func() bool) (io.ReadCloser, int64, error) {
	return openRangeWithin(root, name, offset, length, size, mtime, hash, true, canceled)
}

// cancelCheckReader stops a verification read when the upload generation or
// its direct session is no longer current.
type cancelCheckReader struct {
	reader   io.Reader
	canceled func() bool
}

// Read returns errUploadCanceled before asking the underlying reader for more
// bytes once cancellation has been requested.
func (r *cancelCheckReader) Read(p []byte) (int, error) {
	if r.canceled() {
		return 0, errUploadCanceled
	}
	return r.reader.Read(p)
}

// openRangeWithin implements the bounded open, optionally pinned to metadata
// and content. exactHash is empty for the non-exact compatibility path, and
// canceled is used only while an exact upload is being verified.
func openRangeWithin(root, name string, offset, length, size, mtime int64, exactHash string, exact bool, canceled func() bool) (io.ReadCloser, int64, error) {
	if offset < 0 {
		return nil, 0, errors.New("negative offset")
	}
	if exact && canceled != nil && canceled() {
		return nil, 0, errUploadCanceled
	}
	file, info, err := openRegular(root, name)
	if err != nil {
		return nil, 0, err
	}
	if exact && (info.Size() != size || info.ModTime().Unix() != mtime || len(exactHash) != sha256.Size*2) {
		_ = file.Close()
		return nil, 0, errors.New("file changed before upload")
	}
	if exact {
		// Hash the opened descriptor, not a second pathname lookup. Recheck the
		// descriptor and the share-relative path afterwards so a replacement
		// cannot be mistaken for the bytes that were just hashed.
		h := sha256.New()
		var source io.Reader = file
		if canceled != nil {
			source = &cancelCheckReader{reader: file, canceled: canceled}
		}
		_, copyErr := io.Copy(h, source)
		if copyErr != nil {
			_ = file.Close()
			return nil, 0, copyErr
		}
		if canceled != nil && canceled() {
			_ = file.Close()
			return nil, 0, errUploadCanceled
		}
		after, statErr := file.Stat()
		if statErr != nil {
			_ = file.Close()
			return nil, 0, statErr
		}
		if !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
			_ = file.Close()
			return nil, 0, errors.New("file changed while verifying upload")
		}
		if hex.EncodeToString(h.Sum(nil)) != exactHash {
			_ = file.Close()
			return nil, 0, errors.New("file content changed before upload")
		}
		current, recheckErr := RegularFileInfo(root, name)
		if recheckErr != nil {
			_ = file.Close()
			return nil, 0, recheckErr
		}
		if !os.SameFile(after, current) || current.Size() != after.Size() || !current.ModTime().Equal(after.ModTime()) {
			_ = file.Close()
			return nil, 0, errors.New("file changed while verifying upload")
		}
		if canceled != nil && canceled() {
			_ = file.Close()
			return nil, 0, errUploadCanceled
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			_ = file.Close()
			return nil, 0, err
		}
	}
	if offset > 0 {
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			_ = file.Close()
			return nil, 0, err
		}
	}
	remain := info.Size() - offset
	if remain < 0 {
		remain = 0
	}
	if length > 0 && length < remain {
		remain = length
	}
	if exact && canceled != nil && canceled() {
		_ = file.Close()
		return nil, 0, errUploadCanceled
	}
	return &limitedReadCloser{file, remain}, remain, nil
}

// openRangeAbsolute anchors the legacy path-based API at the volume root. New
// callers should use OpenRangeWithin with an explicit configured share root.
func openRangeAbsolute(path string, offset, length int64) (io.ReadCloser, int64, error) {
	root, rel, err := absoluteParts(path)
	if err != nil {
		return nil, 0, err
	}
	return OpenRangeWithin(root, rel, offset, length)
}

// isRegularAbsolute applies the same no-follow checks to a legacy absolute path.
func isRegularAbsolute(path string) bool {
	root, rel, err := absoluteParts(path)
	if err != nil {
		return false
	}
	_, err = RegularFileInfo(root, rel)
	return err == nil
}
