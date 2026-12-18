package storage

import (
	"path/filepath"
	"testing"
)

// TestTemplatePreviewRoundTrip checks that a missing theme is listed once,
// that storing the swatch removes it from that list, and that deleting the
// theme deletes the swatch.
func TestTemplatePreviewRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const id = "abcd1234abcd1234"
	if err := s.SaveTemplate(id, "Gunnm", "<p>x</p>", "body{}", "a", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTemplate("light", "Light", "", "", "f2f", ""); err != nil {
		t.Fatal(err)
	}
	missing, err := s.TemplatesMissingPreview(8)
	if err != nil || len(missing) != 1 || missing[0] != id {
		t.Fatalf("missing %+v err %v", missing, err)
	}
	want := TemplatePreview{Color: "#120e0c", Ink: "#f4ead8", Image: "data:image/jpeg;base64,aa", Width: 480, Height: 270}
	if err := s.SaveTemplatePreview(id, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetTemplatePreview(id)
	if err != nil || !ok || got != want {
		t.Fatalf("stored %+v ok %v err %v", got, ok, err)
	}
	missing, err = s.TemplatesMissingPreview(8)
	if err != nil || len(missing) != 0 {
		t.Fatalf("still missing %+v err %v", missing, err)
	}
	if err := s.NoteTemplateReport(id, "abcdabcdabcdabcd", 20); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteTemplateUpload("Gunnm", id, "add", 10); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTemplate(id); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.GetTemplatePreview(id); err != nil || ok {
		t.Fatalf("preview left ok %v err %v", ok, err)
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
