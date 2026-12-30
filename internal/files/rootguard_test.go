package files

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRootGuardRejectsRootReplacement verifies that a real directory moved
// into a configured path cannot inherit the old root's identity.
func TestRootGuardRejectsRootReplacement(t *testing.T) {
	base := t.TempDir()
	original := filepath.Join(base, "original")
	replacement := filepath.Join(base, "replacement")
	if err := os.Mkdir(original, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(replacement, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(replacement, "visible.txt"), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	guard, err := NewRootGuard(original)
	if err != nil {
		t.Fatal(err)
	}
	oldPath := original + "-old"
	if err := os.Rename(original, oldPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, original); err != nil {
		t.Fatal(err)
	}
	if err := guard.Validate(); err == nil {
		t.Fatal("root replacement passed validation")
	}
	if _, _, err := guard.HashRegular("visible.txt"); err == nil {
		t.Fatal("replacement root was used for a file hash")
	}
}

// TestIndexRejectsHardlinkedFile checks that indexing does not publish an
// outside inode merely because it has a regular file name inside the share.
// The rest of the share is still indexed.
func TestIndexRejectsHardlinkedFile(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "outside.txt")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "kept.txt"), []byte("kept"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "visible.txt")
	if err := os.Link(target, link); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !hasMultipleLinks(info) {
		t.Skip("platform does not expose the link count")
	}
	metas, skipped, err := IndexDirSkipped(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if skipped < 1 {
		t.Fatal("hard-linked file was not counted as skipped")
	}
	if len(metas) != 1 || metas[0].Name != "kept.txt" {
		t.Fatalf("indexed %+v", metas)
	}
}
