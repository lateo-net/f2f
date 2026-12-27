package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"f2f/internal/files"
)

// writeSecurityTestFile writes one test file without following a link.
func writeSecurityTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

// TestRegularFileInfoRejectsSymlinkedParent checks that a final Lstat check
// cannot be bypassed by replacing a parent directory with a link.
func TestRegularFileInfoRejectsSymlinkedParent(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeSecurityTestFile(t, filepath.Join(outside, "secret.txt"), "not shared")
	if err := os.Symlink(outside, filepath.Join(root, "sub")); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if _, err := files.RegularFileInfo(root, filepath.Join("sub", "secret.txt")); err == nil {
		t.Fatal("RegularFileInfo followed a symlinked parent")
	}
}

// TestOpenRangeRejectsSymlinkedParent covers the legacy absolute-path API too.
func TestOpenRangeRejectsSymlinkedParent(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeSecurityTestFile(t, filepath.Join(outside, "secret.txt"), "not shared")
	if err := os.Symlink(outside, filepath.Join(root, "sub")); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	path := filepath.Join(root, "sub", "secret.txt")
	if _, _, err := files.OpenRange(path, 0, -1); err == nil {
		t.Fatal("OpenRange followed a symlinked parent")
	}
}

// TestHandleGetRejectsOutsideRegularFile ensures that an innocent cache name
// cannot make an arbitrary regular file outside the configured share readable.
func TestHandleGetRejectsOutsideRegularFile(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "innocent.txt")
	writeSecurityTestFile(t, outside, "not shared")
	info, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	c.config.SharedDirs = []SharedDir{{Path: root}}
	c.config.Communities = []CommunityConfig{{ID: "community", Name: "community", Secret: "secret"}}
	c.fileIdx["innocent.txt"] = files.FileMeta{
		Name: "innocent.txt", Path: outside, Size: info.Size(), Mtime: info.ModTime().Unix(),
	}
	payload, err := json.Marshal(files.GetReq{Name: "innocent.txt"})
	if err != nil {
		t.Fatal(err)
	}
	c.handleGet("peer0123", "community", payload)
	if len(c.uploads) != 0 {
		t.Fatalf("outside file was queued for upload: %+v", c.uploads)
	}
}
