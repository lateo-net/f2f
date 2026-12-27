package files

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestWriteRangeWithinRejectsSymlink checks that a partial download cannot
// follow a pre-existing link and overwrite a file outside the download root.
func TestWriteRangeWithinRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "config")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "file.part")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := WriteRangeWithin(root, "file.part", 0, []byte("replace")); err == nil {
		t.Fatal("symlinked partial file was opened for writing")
	}
	body, err := os.ReadFile(target)
	if err != nil || string(body) != "keep" {
		t.Fatalf("outside target changed: %q, %v", body, err)
	}
}

// TestWriteRangeWithinRejectsHardlink checks that a hard link cannot turn a
// partial download into a write to another directory entry's inode.
func TestWriteRangeWithinRejectsHardlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "config")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "file.part")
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
	if err := WriteRangeWithin(root, "file.part", 0, []byte("replace")); err == nil {
		t.Fatal("hard-linked partial file was opened for writing")
	}
	body, err := os.ReadFile(target)
	if err != nil || string(body) != "keep" {
		t.Fatalf("outside target changed: %q, %v", body, err)
	}
}

// TestRenameWithinRefusesOverwrite checks normal completion and ensures an
// existing destination is never replaced by a download finalization.
func TestRenameWithinRefusesOverwrite(t *testing.T) {
	root := t.TempDir()
	if err := WriteRangeWithin(root, "file.part", 0, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if err := RenameWithin(root, "file.part", "file"); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(root, "file"))
	if err != nil || string(body) != "new" {
		t.Fatalf("renamed body = %q, %v", body, err)
	}
	if err := WriteRangeWithin(root, "file.part", 0, []byte("other")); err != nil {
		t.Fatal(err)
	}
	if err := RenameWithin(root, "file.part", "file"); err == nil {
		t.Fatal("rename overwrote an existing destination")
	}
	body, err = os.ReadFile(filepath.Join(root, "file"))
	if err != nil || string(body) != "new" {
		t.Fatalf("destination changed: %q, %v", body, err)
	}
}

// TestRenameWithinConcurrentDestinationIsNotOverwritten checks the atomic
// no-overwrite property when several publishers race for one destination.
func TestRenameWithinConcurrentDestinationIsNotOverwritten(t *testing.T) {
	root := t.TempDir()
	const publishers = 12
	start := make(chan struct{})
	errs := make(chan error, publishers)
	var wg sync.WaitGroup
	for i := 0; i < publishers; i++ {
		name := fmt.Sprintf("source-%d.part", i)
		body := []byte(fmt.Sprintf("publisher-%d", i))
		if err := os.WriteFile(filepath.Join(root, name), body, 0600); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			<-start
			errs <- RenameWithin(root, name, "published")
		}(name)
	}
	close(start)
	wg.Wait()
	close(errs)
	succeeded := 0
	for err := range errs {
		if err == nil {
			succeeded++
		}
	}
	if succeeded == 0 {
		t.Skip("hard links are unavailable on this filesystem")
	}
	if succeeded != 1 {
		t.Fatalf("concurrent publishers succeeded %d times, want one", succeeded)
	}
	body, err := os.ReadFile(filepath.Join(root, "published"))
	if err != nil {
		t.Fatal(err)
	}
	if len(body) < 10 || string(body[:10]) != "publisher-" {
		t.Fatalf("unexpected published body %q", body)
	}
}

// TestRenameWithinFinishesInterruptedHiddenLink checks recovery after a
// Link+Remove sequence was interrupted with both names still present.
func TestRenameWithinFinishesInterruptedHiddenLink(t *testing.T) {
	root := t.TempDir()
	oldName := ".file.abc.part"
	if err := os.WriteFile(filepath.Join(root, oldName), []byte("complete"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, oldName), filepath.Join(root, "file")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	if err := RenameWithin(root, oldName, "file"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, oldName)); !os.IsNotExist(err) {
		t.Fatalf("old hidden name remains after recovery: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(root, "file"))
	if err != nil || string(body) != "complete" {
		t.Fatalf("recovered body = %q, %v", body, err)
	}
}
