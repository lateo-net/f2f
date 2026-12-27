package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestOpenRangeWithinExactWithCancelStopsHash verifies that an obsolete exact
// upload can interrupt its descriptor hash instead of reading the whole file.
func TestOpenRangeWithinExactWithCancelStopsHash(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "visible.txt")
	if err := os.WriteFile(path, make([]byte, 256*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	hash, info, err := HashRegular(root, "visible.txt")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, _, err = OpenRangeWithinExactWithCancel(root, "visible.txt", 0, -1, info.Size(), info.ModTime().Unix(), hash, func() bool {
		calls++
		return calls >= 4
	})
	if !errors.Is(err, errUploadCanceled) {
		t.Fatalf("cancellation error = %v, calls = %d", err, calls)
	}
	if calls < 4 {
		t.Fatalf("cancellation callback was not polled during hashing: %d", calls)
	}
}

// TestOpenRangeWithinExactWithCancelBeforeOpen verifies that an already
// retired upload does not even open the candidate file.
func TestOpenRangeWithinExactWithCancelBeforeOpen(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "visible.txt")
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	hash, info, err := HashRegular(root, "visible.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = OpenRangeWithinExactWithCancel(root, "visible.txt", 0, -1, info.Size(), info.ModTime().Unix(), hash, func() bool { return true })
	if !errors.Is(err, errUploadCanceled) {
		t.Fatalf("pre-canceled open error = %v", err)
	}
}
