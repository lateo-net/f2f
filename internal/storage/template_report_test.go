package storage

import (
	"fmt"
	"path/filepath"
	"testing"
)

// TestTemplateReportCapsAndRemoval checks that one theme keeps 32 reporters,
// that a repeat does not add a row, and that removal requires a report.
func TestTemplateReportCapsAndRemoval(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const id = "abcd1234abcd1234"
	if err := s.SaveTemplate(id, "Gunnm", "<p>x</p>", "body{}", "a", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteTemplateUpload("Gunnm", id, "add", 10); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveReportedTemplate(id); err != ErrTemplateNotReported {
		t.Fatalf("unreported delete: %v", err)
	}
	for i := 0; i < TemplateReportCap+1; i++ {
		if err := s.NoteTemplateReport(id, peerID(i), int64(100+i)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.ListTemplateReports()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != TemplateReportCap {
		t.Fatalf("stored %d", len(rows))
	}
	if err := s.NoteTemplateReport(id, rows[0].Peer, 999); err != nil {
		t.Fatal(err)
	}
	again, err := s.ListTemplateReports()
	if err != nil || len(again) != TemplateReportCap {
		t.Fatalf("repeat stored %d err %v", len(again), err)
	}
	ids, err := s.ListReportedTemplateIDs()
	if err != nil || len(ids) != 1 || ids[0] != id {
		t.Fatalf("ids %+v err %v", ids, err)
	}
	if err := s.RemoveReportedTemplate(id); err != nil {
		t.Fatal(err)
	}
	ok, err := s.TemplateExists(id)
	if err != nil || ok {
		t.Fatalf("still stored %v err %v", ok, err)
	}
	left, err := s.ListTemplateReports()
	if err != nil || len(left) != 0 {
		t.Fatalf("reports left %+v err %v", left, err)
	}
	hist, err := s.ListTemplateHistory()
	if err != nil {
		t.Fatal(err)
	}
	if len(hist["Gunnm"]) != 0 {
		t.Fatalf("history left %+v", hist["Gunnm"])
	}
}

// TestSaveTemplateFillsAMissingAuthor checks that the first author label is kept
// and that a later save fills a label that was never stored.
// The user who uploaded the theme is a separate column.
func TestSaveTemplateFillsAMissingAuthor(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const id = "abcd1234abcd1234"
	first := peerID(1)
	if err := s.SaveTemplate(id, "Gunnm", "<p>x</p>", "body{}", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTemplate(id, "Gunnm", "<p>x</p>", "body{}", first, ""); err != nil {
		t.Fatal(err)
	}
	if got := templateAuthor(t, s, id); got != first {
		t.Fatalf("filled author %q", got)
	}
	if err := s.SaveTemplate(id, "Gunnm", "<p>x</p>", "body{}", peerID(2), ""); err != nil {
		t.Fatal(err)
	}
	if got := templateAuthor(t, s, id); got != first {
		t.Fatalf("replaced author %q", got)
	}
}

// TestNoteTemplateUploaderKeepsTheFirstPeer checks that a display name is
// refused and that the first signed peer stays.
func TestNoteTemplateUploaderKeepsTheFirstPeer(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const id = "abcd1234abcd1234"
	if err := s.SaveTemplate(id, "Gunnm", "<p>x</p>", "body{}", "local", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteTemplateUploader(id, "local"); err == nil {
		t.Fatal("label accepted")
	}
	if got := templateField(t, s, id, "uploader"); got != "" {
		t.Fatalf("label stored %q", got)
	}
	first := peerID(1)
	if err := s.NoteTemplateUploader(id, first); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteTemplateUploader(id, peerID(2)); err != nil {
		t.Fatal(err)
	}
	if got := templateField(t, s, id, "uploader"); got != first {
		t.Fatalf("uploader %q", got)
	}
	if got := templateField(t, s, id, "author"); got != "local" {
		t.Fatalf("author %q", got)
	}
}

// templateAuthor reads the author label stored for one theme.
func templateAuthor(t *testing.T, s *Store, id string) string {
	t.Helper()
	return templateField(t, s, id, "author")
}

// templateField reads one column of a stored theme.
func templateField(t *testing.T, s *Store, id, key string) string {
	t.Helper()
	rows, err := s.ListTemplates()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row["id"] == id {
			return row[key]
		}
	}
	t.Fatalf("missing %s", id)
	return ""
}

// peerID builds a distinct reporter id for the cap test.
// The server checks that a real report is the hash of a signing key.
func peerID(i int) string {
	return fmt.Sprintf("%016x", i+1)
}
