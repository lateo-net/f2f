package storage

import (
	"path/filepath"
	"testing"
)

// TestWallRevisionTracksPersistedChanges checks that appends and visible-to-
// hidden transitions change the revision used by other server processes.
func TestWallRevisionTracksPersistedChanges(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if rev, err := s.WallRevision("cid"); err != nil || rev != 0 {
		t.Fatalf("empty revision = %d, %v", rev, err)
	}
	hash, tip, state, err := s.AppendWallRecord("cid", "peer", "", "post", []byte("body"), 100, 1000)
	if err != nil || state != "ok" {
		t.Fatalf("append = %q, %q, %v", hash, state, err)
	}
	first, err := s.WallRevision("cid")
	if err != nil || first == 0 {
		t.Fatalf("append revision = %d, %v", first, err)
	}
	if err := s.HideWallRecord("cid", hash); err != nil {
		t.Fatal(err)
	}
	hidden, err := s.WallRevision("cid")
	if err != nil || hidden == first {
		t.Fatalf("hide did not change revision: %d -> %d, %v", first, hidden, err)
	}
	if err := s.HideWallRecord("cid", hash); err != nil {
		t.Fatal(err)
	}
	if again, err := s.WallRevision("cid"); err != nil || again != hidden {
		t.Fatalf("repeated hide changed revision: %d -> %d, %v", hidden, again, err)
	}
	if _, _, state, err := s.AppendWallRecord("cid", "peer", tip, "post", []byte("next"), 100, 1000); err != nil || state != "ok" {
		t.Fatalf("second append state=%q err=%v", state, err)
	}
	if next, err := s.WallRevision("cid"); err != nil || next == hidden {
		t.Fatalf("second append did not change revision: %d -> %d, %v", hidden, next, err)
	}
}
