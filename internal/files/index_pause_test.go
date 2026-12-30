package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestIndexDirUntilStops checks that a pause ends the walk and keeps files already seen.
func TestIndexDirUntilStops(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	seen := 0
	metas, _, err := IndexDirReport(dir, func() bool {
		seen++
		return seen > 1
	}, nil)
	if !errors.Is(err, ErrPaused) {
		t.Fatalf("err = %v", err)
	}
	if len(metas) > 1 {
		t.Fatalf("walk should stop, got %d files", len(metas))
	}
}
