package files

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestIndexDirReturnsWalkErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	if _, _, err := IndexDirSkipped(missing, nil); err == nil {
		t.Fatal("a missing share root was reported as a complete empty index")
	}
}

func TestIndexDirRejectsSymlinkedRoot(t *testing.T) {
	parent := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "secret.txt"), "not shared")
	root := filepath.Join(parent, "shared")
	if err := os.Symlink(outside, root); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	metas, _, err := IndexDirSkipped(root, nil)
	if err == nil {
		t.Fatalf("a symlinked share root produced a complete index: %+v", metas)
	}
}

func TestIndexDirSkipsFileAndDirectorySymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "secret.txt"), "not shared")
	writeTestFile(t, filepath.Join(root, "visible.txt"), "shared")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "file-link.txt")); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "directory-link")); err != nil {
		t.Skipf("directory symlinks are unavailable: %v", err)
	}

	metas, _, err := IndexDirSkipped(root, nil)
	if err != nil {
		t.Fatalf("IndexDirSkipped returned an error: %v", err)
	}
	if len(metas) != 1 || metas[0].Name != "visible.txt" {
		t.Fatalf("indexed entries = %+v, want only visible.txt", metas)
	}
}

func TestOpenRangeRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "secret.txt")
	writeTestFile(t, target, "not shared")
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if _, _, err := OpenRange(link, 0, -1); err == nil {
		t.Fatal("OpenRange followed a symlink")
	}
}

func TestOpenRangeReadsRegularFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "visible.txt")
	writeTestFile(t, path, "abcdef")
	r, remain, err := OpenRange(path, 2, 2)
	if err != nil {
		t.Fatalf("OpenRange returned an error: %v", err)
	}
	defer r.Close()
	buf := make([]byte, 4)
	n, err := r.Read(buf)
	if err != nil || n != 2 || string(buf[:n]) != "cd" || remain != 2 {
		t.Fatalf("Read = %d, %v, %q; remain = %d", n, err, buf[:n], remain)
	}
}

// TestOpenRangeWithinExactRejectsChangedMetadata ensures that a queued upload
// cannot open a different file after the request was validated.
func TestOpenRangeWithinExactRejectsChangedMetadata(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "visible.txt")
	writeTestFile(t, path, "before")
	hash, info, err := HashRegular(root, "visible.txt")
	if err != nil {
		t.Fatal(err)
	}
	r, _, err := OpenRangeWithinExact(root, "visible.txt", 0, -1, info.Size(), info.ModTime().Unix(), hash)
	if err != nil {
		t.Fatalf("unchanged file was rejected: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, "after-change")
	if _, _, err := OpenRangeWithinExact(root, "visible.txt", 0, -1, info.Size(), info.ModTime().Unix(), hash); err == nil {
		t.Fatal("OpenRangeWithinExact opened a file with different metadata")
	}
}

// TestOpenRangeWithinExactRejectsSameSizeReplacement verifies that preserving
// size and mtime does not let new bytes bypass the queued content hash.
func TestOpenRangeWithinExactRejectsSameSizeReplacement(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "visible.txt")
	writeTestFile(t, path, "before")
	hash, info, err := HashRegular(root, "visible.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, "after!")
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenRangeWithinExact(root, "visible.txt", 0, -1, info.Size(), info.ModTime().Unix(), hash); err == nil {
		t.Fatal("same-size replacement with restored mtime was accepted")
	}
}
