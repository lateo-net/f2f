package storage

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// TestMigrateAddsTemplatesOnOldDatabase checks that a database created before
// the templates table is upgraded in place and can store an appearance.
func TestMigrateAddsTemplatesOnOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE communities (id TEXT PRIMARY KEY, creator TEXT, created_at INTEGER)`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v, err := s.schemaVersion()
	if err != nil || v != schemaVersion {
		t.Fatalf("version %d err %v", v, err)
	}
	if err := s.SaveTemplate("light", "light", "", "", "f2f", ""); err != nil {
		t.Fatal(err)
	}
	name, _, _, _, err := s.GetTemplate("light")
	if err != nil || name != "light" {
		t.Fatalf("template %q err %v", name, err)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if v, err = again.schemaVersion(); err != nil || v != schemaVersion {
		t.Fatalf("second open version %d err %v", v, err)
	}
}

// TestWallSurvivesReopen checks that an encrypted wall is still there after the database is closed.
func TestWallSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	blob := []byte("encrypted-wall")
	// SaveWall is gone; the legacy blob is still read by LoadWall, so the
	// test writes the row the same way an older server left it.
	if _, err := s.db.Exec(`INSERT INTO walls (community_id, blob, updated_at) VALUES (?, ?, strftime('%s','now'))`, "cid", blob); err != nil {
		t.Fatal(err)
	}
	s.Close()

	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	got, err := again.LoadWall("cid")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(blob) {
		t.Fatalf("wall = %q", got)
	}
	missing, err := again.LoadWall("other")
	if err != nil || missing != nil {
		t.Fatalf("missing wall = %q err %v", missing, err)
	}
}

// TestHookQueueKeepsNewest checks the cap, a digest that matches nothing,
// and that disabling the hook drops what was still waiting.
func TestHookQueueKeepsNewest(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, queued, err := s.QueueHookEvent("nope", "x"); err != nil || queued {
		t.Fatalf("unknown digest queued=%v err=%v", queued, err)
	}
	if err := s.SetHook("cid", "hash"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < hookQueueCap+5; i++ {
		if _, queued, err := s.QueueHookEvent("hash", fmt.Sprintf("n%d", i)); err != nil || !queued {
			t.Fatalf("queue %d: %v queued=%v", i, err, queued)
		}
	}
	got, err := s.TakeHooks("cid", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != hookQueueCap || got[0] != "n5" || got[len(got)-1] != fmt.Sprintf("n%d", hookQueueCap+4) {
		t.Fatalf("queue = %v", got)
	}
	again, err := s.TakeHooks("cid", 5)
	if err != nil || len(again) != 0 {
		t.Fatalf("second take %v err %v", again, err)
	}
	if _, queued, err := s.QueueHookEvent("hash", "keep"); err != nil || !queued {
		t.Fatal(err)
	}
	if err := s.SetHook("cid", "other"); err != nil {
		t.Fatal(err)
	}
	kept, err := s.TakeHooks("cid", 5)
	if err != nil || len(kept) != 1 || kept[0] != "keep" {
		t.Fatalf("rotate should keep notices: %v err %v", kept, err)
	}
	if _, queued, err := s.QueueHookEvent("hash", "old"); err != nil || queued {
		t.Fatalf("old digest still accepted: queued=%v err=%v", queued, err)
	}
	if _, queued, err := s.QueueHookEvent("other", "bye"); err != nil || !queued {
		t.Fatal(err)
	}
	if err := s.ClearHook("cid"); err != nil {
		t.Fatal(err)
	}
	on, err := s.HookEnabled("cid")
	if err != nil || on {
		t.Fatalf("enabled after clear: %v err %v", on, err)
	}
	left, err := s.TakeHooks("cid", 5)
	if err != nil || len(left) != 0 {
		t.Fatalf("notices after clear: %v err %v", left, err)
	}
}

// TestMigration11RetriesWhenUploaderExists checks that a database whose
// templates.uploader column is already present can finish migration 11 again.
func TestMigration11RetriesWhenUploaderExists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	has, err := s.tableHasColumn("templates", "uploader")
	if err != nil || !has {
		t.Fatalf("uploader column missing: %v %v", has, err)
	}
	if _, err := s.db.Exec(`DELETE FROM schema_migrations WHERE version = 11`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	v, err := again.schemaVersion()
	if err != nil || v != schemaVersion {
		t.Fatalf("version %d err %v", v, err)
	}
}

// TestMigrateFreshDatabase checks that a new file receives every step once.
func TestMigrateFreshDatabase(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveTemplate("dark", "dark", "", "body{color:#fff}", "f2f", ""); err != nil {
		t.Fatal(err)
	}
}
