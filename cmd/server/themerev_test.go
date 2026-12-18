package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"f2f/internal/protocol"
	"f2f/internal/storage"
)

// TestThemeCatalogRevChangesWhenAThemeIsSaved checks that the announced
// revision moves after an upload, and that light and dark do not move it.
func TestThemeCatalogRevChangesWhenAThemeIsSaved(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.Open(dir + "/f2f.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	s := &Server{store: store}
	s.ensureBuiltinTemplates()
	before := s.themeCatalogRev()
	if before == "" {
		t.Fatal("empty catalog should still have a revision")
	}
	s.ensureBuiltinTemplates()
	s.forgetThemeCatalog()
	if got := s.themeCatalogRev(); got != before {
		t.Fatalf("builtin rewrite changed the revision: %s -> %s", before, got)
	}
	if err := store.SaveTemplate("abcdef0123456789", "Army", "<p>a</p>", "body{color:#111}", "", ""); err != nil {
		t.Fatal(err)
	}
	s.forgetThemeCatalog()
	after := s.themeCatalogRev()
	if after == "" || after == before {
		t.Fatalf("save did not change the revision: %s", after)
	}

	info := httptest.NewRecorder()
	s.handleServerInfo(info, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	var body struct {
		ThemesRev string `json:"themes_rev"`
	}
	if err := json.Unmarshal(info.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.ThemesRev != after {
		t.Fatalf("info rev %q want %q", body.ThemesRev, after)
	}
	if protocol.ThemesHeader != "X-F2f-Themes" {
		t.Fatalf("header %s", protocol.ThemesHeader)
	}

	live, cid := wallChainFixture(t)
	live.ensureBuiltinTemplates()
	want := live.themeCatalogRev()
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	rec := postPresenceAt(live, cid, id, "127.0.0.1:1")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("presence: %d %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(protocol.ThemesHeader); got != want {
		t.Fatalf("presence rev %q want %q", got, want)
	}
}
