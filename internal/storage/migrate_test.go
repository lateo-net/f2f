package storage

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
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

// TestMigration11RetriesWhenUploaderExists checks that a database at version
// 10 whose templates.uploader column is already present can finish migration
// 11 again. The recorded version is deliberately 10: starting at 12 would
// skip the code this test is meant to exercise.
func TestMigration11RetriesWhenUploaderExists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY);
		INSERT INTO schema_migrations (version) VALUES (10);
		CREATE TABLE communities (id TEXT PRIMARY KEY, creator TEXT, created_at INTEGER);
		CREATE TABLE templates (
			id TEXT PRIMARY KEY, name TEXT, html TEXT, css TEXT, author TEXT,
			preferred_lang TEXT, created_at INTEGER, uploader TEXT NOT NULL DEFAULT ''
		);`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	has, err := s.tableHasColumn("templates", "uploader")
	if err != nil || !has {
		t.Fatalf("uploader column missing: %v %v", has, err)
	}
	v, err := s.schemaVersion()
	if err != nil || v != schemaVersion {
		t.Fatalf("version %d err %v", v, err)
	}
}

// TestMigration8RetriesWithOneHistoryColumn checks both possible interrupted
// states: template_id was added before op, or op was added before template_id.
func TestMigration8RetriesWithOneHistoryColumn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		column string
	}{
		{name: "id present", column: "template_id TEXT NOT NULL DEFAULT ''"},
		{name: "op present", column: "op TEXT NOT NULL DEFAULT 'add'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f2f.db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.Exec(`
				CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY);
				INSERT INTO schema_migrations (version) VALUES (7);
				CREATE TABLE templates (id TEXT PRIMARY KEY, name TEXT, created_at INTEGER);
				INSERT INTO templates (id, name, created_at) VALUES ('old', 'asimov', 100);
				CREATE TABLE template_history (
					id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL,
					created_at INTEGER NOT NULL, ` + tc.column + `
				);
				INSERT INTO template_history (name, created_at) VALUES ('asimov', 100);`)
			if err != nil {
				db.Close()
				t.Fatal(err)
			}
			db.Close()

			s, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var id, op string
			if err := s.db.QueryRow(`SELECT template_id, op FROM template_history`).Scan(&id, &op); err != nil {
				t.Fatal(err)
			}
			if id != "old" || op != "add" {
				t.Fatalf("backfill id=%q op=%q", id, op)
			}
		})
	}
}

// TestConcurrentOpenMigratesLegacyHistory checks that two opens starting at
// migration 7 tolerate the same history-column alterations and backfill.
func TestConcurrentOpenMigratesLegacyHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY);
		INSERT INTO schema_migrations (version) VALUES (7);
		CREATE TABLE templates (id TEXT PRIMARY KEY, name TEXT, created_at INTEGER);
		INSERT INTO templates (id, name, created_at) VALUES ('old', 'asimov', 100);
		CREATE TABLE template_history (
			id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);
		INSERT INTO template_history (name, created_at) VALUES ('asimov', 100);`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := Open(path)
			if err == nil {
				err = s.Close()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent legacy open: %v", err)
		}
	}
}

// TestConcurrentOpenMigratesOnce checks that two processes opening a fresh
// database do not race column alterations or schema-version inserts.
func TestConcurrentOpenMigratesOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := Open(path)
			if err == nil {
				err = s.Close()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent open: %v", err)
		}
	}
}

// TestMigrationRepairsMarkedIncompleteHistory checks that a version row cannot
// hide a partially upgraded history table from the current queries.
func TestMigrationRepairsMarkedIncompleteHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY);
		INSERT INTO schema_migrations (version) VALUES (8);
		CREATE TABLE communities (id TEXT PRIMARY KEY, creator TEXT, created_at INTEGER);
		CREATE TABLE templates (id TEXT PRIMARY KEY, name TEXT, created_at INTEGER);
		INSERT INTO templates (id, name, created_at) VALUES ('old', 'asimov', 100);
		CREATE TABLE template_history (
			id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL,
			created_at INTEGER NOT NULL, template_id TEXT NOT NULL DEFAULT ''
		);
		INSERT INTO template_history (name, created_at) VALUES ('asimov', 100);`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var id, op string
	if err := s.db.QueryRow(`SELECT template_id, op FROM template_history`).Scan(&id, &op); err != nil {
		t.Fatalf("marked history was not repaired: %v", err)
	}
	if id != "old" || op != "add" {
		t.Fatalf("repaired history id=%q op=%q", id, op)
	}
}

// TestMigrationRepairsMarkedMissingTables checks that a recorded current
// version does not make a database with missing objects unusable.
func TestMigrationRepairsMarkedMissingTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY);
		INSERT INTO schema_migrations (version) VALUES (13);`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM walls`).Scan(&count); err != nil {
		t.Fatalf("missing walls table was not recreated: %v", err)
	}
	if _, err := s.ListTemplates(); err != nil {
		t.Fatalf("recreated templates table is unusable: %v", err)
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
