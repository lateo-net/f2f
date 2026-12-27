package storage

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

// TestTemplateUploadVersionChangesWithinOneSecond checks that two saves with
// the same timestamp still produce different catalog versions.
func TestTemplateUploadVersionChangesWithinOneSecond(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if op, err := s.SaveTemplateUpload("themeone", "Army", "<p>one</p>", "body{color:#111}", "", "", "", 100); err != nil || op != "add" {
		t.Fatalf("first upload op=%q err=%v", op, err)
	}
	if op, err := s.SaveTemplateUpload("themeone", "Army", "<p>one</p>", "body{color:#222}", "", "", "", 100); err != nil || op != "update" {
		t.Fatalf("second upload op=%q err=%v", op, err)
	}
	rows, err := s.ListTemplates()
	if err != nil || len(rows) != 1 || rows[0]["version"] != "2" || rows[0]["created_at"] != "100" {
		t.Fatalf("versioned rows = %+v, %v", rows, err)
	}
	name, _, css, _, createdAt, version, err := s.GetTemplateVersioned("themeone")
	if err != nil || name != "Army" || css != "body{color:#222}" || createdAt != 100 || version != 2 {
		t.Fatalf("versioned template = %q %q %d %d, %v", name, css, createdAt, version, err)
	}
}

// TestTemplateUploadRollsBackTheWholeSave checks that a history failure cannot
// leave a template row or an invalidated preview behind.
func TestTemplateUploadRollsBackTheWholeSave(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.SaveTemplateUpload("themeone", "Army", "<p>one</p>", "body{color:#111}", "", "", "", 100); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTemplatePreview("themeone", TemplatePreview{Color: "old"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_history BEFORE INSERT ON template_history
		BEGIN SELECT RAISE(ABORT, 'history unavailable'); END;`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveTemplateUpload("themeone", "Army", "<p>two</p>", "body{color:#222}", "", "", "", 101); err == nil {
		t.Fatal("upload succeeded despite the history failure")
	}
	_, _, css, _, err := s.GetTemplate("themeone")
	if err != nil || css != "body{color:#111}" {
		t.Fatalf("template after rollback = %q, %v", css, err)
	}
	if p, ok, err := s.GetTemplatePreview("themeone"); err != nil || !ok || p.Color != "old" {
		t.Fatalf("preview after rollback = %+v, %v, %v", p, ok, err)
	}
}

// TestStalePreviewCannotOverwriteANewerTemplate checks the version guard used
// by asynchronous preview builders.
func TestStalePreviewCannotOverwriteANewerTemplate(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.SaveTemplateUpload("themeone", "Army", "<p>one</p>", "body{color:#111}", "", "", "", 100); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTemplatePreviewVersion("themeone", 1, TemplatePreview{Color: "old"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveTemplateUpload("themeone", "Army", "<p>one</p>", "body{color:#222}", "", "", "", 101); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTemplatePreviewVersion("themeone", 1, TemplatePreview{Color: "stale"}); !errors.Is(err, ErrTemplateChanged) {
		t.Fatalf("stale preview error = %v", err)
	}
	if _, ok, err := s.GetTemplatePreview("themeone"); err != nil || ok {
		t.Fatalf("stale preview was installed: ok=%v err=%v", ok, err)
	}
	if err := s.SaveTemplatePreviewVersion("themeone", 2, TemplatePreview{Color: "new"}); err != nil {
		t.Fatal(err)
	}
	if p, ok, err := s.GetTemplatePreview("themeone"); err != nil || !ok || p.Color != "new" {
		t.Fatalf("current preview = %+v, %v, %v", p, ok, err)
	}
}

// TestDeleteTemplateIfVersionProtectsAReplacement checks that a stale drop
// cannot delete a row that was saved again after the catalog snapshot.
func TestDeleteTemplateIfVersionProtectsAReplacement(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.SaveTemplateUpload("oldtemplate", "Army", "<p>old</p>", "old", "", "", "", 100); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveTemplateUpload("newtemplate", "Army", "<p>new</p>", "new", "", "", "", 101); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveTemplateUpload("oldtemplate", "Army", "<p>replacement</p>", "replacement", "", "", "", 102); err != nil {
		t.Fatal(err)
	}
	removed, err := s.DeleteTemplateIfVersion("oldtemplate", 1)
	if err != nil || removed {
		t.Fatalf("stale delete removed=%v err=%v", removed, err)
	}
	if exists, err := s.TemplateExists("oldtemplate"); err != nil || !exists {
		t.Fatalf("replacement was deleted: exists=%v err=%v", exists, err)
	}
	removed, err = s.DeleteTemplateIfVersion("oldtemplate", 2)
	if err != nil || !removed {
		t.Fatalf("current duplicate delete removed=%v err=%v", removed, err)
	}
	if exists, err := s.TemplateExists("newtemplate"); err != nil || !exists {
		t.Fatalf("the remaining duplicate was deleted: exists=%v err=%v", exists, err)
	}
}

// TestInvalidHistoryRowDoesNotHideCurrentTemplate checks that a legacy row
// without a template id cannot suppress the visible current-theme fallback.
func TestInvalidHistoryRowDoesNotHideCurrentTemplate(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.SaveTemplateUpload("themeone", "Army", "<p>one</p>", "body{color:#111}", "", "", "", 100); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM template_history`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO template_history (name, created_at, template_id, op) VALUES ('Army', 100, '', 'add')`); err != nil {
		t.Fatal(err)
	}
	history, err := s.ListTemplateHistory()
	if err != nil {
		t.Fatal(err)
	}
	rows := history["Army"]
	if len(rows) != 1 || rows[0].ID != "themeone" || rows[0].Op != "add" {
		t.Fatalf("current history = %+v", rows)
	}
}

// TestTemplateSaveUpdatesLanguage checks that both save entry points retain
// the language supplied with the latest accepted template.
func TestTemplateSaveUpdatesLanguage(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveTemplate("themeone", "Army", "", "", "author", "fr_FR"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTemplate("themeone", "Army", "", "", "author", "en_US"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, lang, err := s.GetTemplate("themeone"); err != nil || lang != "en_US" {
		t.Fatalf("SaveTemplate language = %q, err=%v", lang, err)
	}
	if _, err := s.SaveTemplateUpload("themeone", "Army", "", "", "", "fr_FR", "", 100); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveTemplateUpload("themeone", "Army", "", "", "", "en_US", "", 101); err != nil {
		t.Fatal(err)
	}
	if _, _, _, lang, err := s.GetTemplate("themeone"); err != nil || lang != "en_US" {
		t.Fatalf("SaveTemplateUpload language = %q, err=%v", lang, err)
	}
}

// TestDeleteTemplateIfVersionUsesNormalizedNames checks that duplicate
// cleanup uses the same capitalization and whitespace rules as the catalog.
func TestDeleteTemplateIfVersionUsesNormalizedNames(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveTemplate("oldtemplate", " army ", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTemplate("newtemplate", "Army", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	removed, err := s.DeleteTemplateIfVersion("oldtemplate", 1)
	if err != nil || !removed {
		t.Fatalf("normalized duplicate was not removed: removed=%v err=%v", removed, err)
	}
	if exists, err := s.TemplateExists("newtemplate"); err != nil || !exists {
		t.Fatalf("remaining normalized duplicate was deleted: exists=%v err=%v", exists, err)
	}
}

// TestConcurrentTemplateUploadsHaveOneAddOperation checks the transaction's
// add/update decision when two processes save the same new id together.
func TestConcurrentTemplateUploadsHaveOneAddOperation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f2f.db")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	ops := make(chan string, 2)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, store := range []*Store{first, second} {
		wg.Add(1)
		go func(store *Store) {
			defer wg.Done()
			op, err := store.SaveTemplateUpload("themeone", "Army", "<p>one</p>", "body{color:#111}", "", "", "", 100)
			if err != nil {
				errs <- err
				return
			}
			ops <- op
		}(store)
	}
	wg.Wait()
	close(ops)
	close(errs)
	for err := range errs {
		t.Errorf("concurrent upload: %v", err)
	}
	seen := map[string]bool{}
	for op := range ops {
		seen[op] = true
	}
	if !seen["add"] || !seen["update"] {
		t.Fatalf("operations = %+v, want one add and one update", seen)
	}
}
