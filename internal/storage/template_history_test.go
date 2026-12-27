package storage

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"f2f/internal/templates"

	_ "modernc.org/sqlite"
)

// TestTemplateHistoryKeepsTheLastUploads checks that one theme name remembers
// 25 lines and that a second save of the same id is an update.
func TestTemplateHistoryKeepsTheLastUploads(t *testing.T) {
	s := openHistoryStore(t)
	defer s.Close()
	for i := 1; i <= templates.TemplateHistoryCap+5; i++ {
		id := fmt.Sprintf("a%d", i)
		if err := s.SaveTemplate(id, "Asimov", "", "", "", ""); err != nil {
			t.Fatal(err)
		}
		if err := s.NoteTemplateUpload("asimov", id, "add", int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveTemplate("g1", "Gunnm", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteTemplateUpload("Gunnm", "g1", "add", 7); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteTemplateUpload("Gunnm", "g1", "update", 8); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTemplateHistory()
	if err != nil {
		t.Fatal(err)
	}
	asimov := got["Asimov"]
	if len(asimov) != templates.TemplateHistoryCap {
		t.Fatalf("len %d", len(asimov))
	}
	if asimov[0].At != int64(templates.TemplateHistoryCap+5) || asimov[0].Op != "add" || asimov[len(asimov)-1].At != 6 {
		t.Fatalf("order %+v", asimov)
	}
	gunnm := got["Gunnm"]
	if len(gunnm) != 2 || gunnm[0].ID != "g1" || gunnm[0].Op != "update" || gunnm[0].At != 8 || gunnm[1].Op != "add" {
		t.Fatalf("gunnm %+v", gunnm)
	}
}

// TestMigrateSeedsTemplateHistory checks that themes already stored
// become history lines with their id, and that light is not an upload.
func TestMigrateSeedsTemplateHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO schema_migrations (version) VALUES (6)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(templatesSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO templates (id, name, html, css, author, preferred_lang, created_at) VALUES
		('old', 'asimov', '', '', '', '', 100),
		('new', 'Asimov', '', '', '', '', 200),
		('light', 'light', '', '', '', '', 999)`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.ListTemplateHistory()
	if err != nil {
		t.Fatal(err)
	}
	asimov := got["Asimov"]
	if len(asimov) != 2 || asimov[0].ID != "new" || asimov[0].At != 200 || asimov[0].Op != "add" || asimov[1].ID != "old" || asimov[1].At != 100 {
		t.Fatalf("seed %+v", asimov)
	}
	if _, ok := got["Light"]; ok {
		t.Fatalf("builtin was recorded: %+v", got)
	}
}

// TestListTemplateHistoryShowsAThemeWithoutRows checks that a stored theme
// still has one history line when the history table missed the upload.
func TestListTemplateHistoryShowsAThemeWithoutRows(t *testing.T) {
	s := openHistoryStore(t)
	defer s.Close()
	if _, err := s.db.Exec(`INSERT INTO templates (id, name, html, css, author, preferred_lang, created_at) VALUES ('solo', 'Solo', '', '', '', '', 50)`); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTemplateHistory()
	if err != nil {
		t.Fatal(err)
	}
	solo := got["Solo"]
	if len(solo) != 1 || solo[0].ID != "solo" || solo[0].At != 50 || solo[0].Op != "add" {
		t.Fatalf("solo %+v", solo)
	}
}

// openHistoryStore opens a fresh database for history tests.
func openHistoryStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}
