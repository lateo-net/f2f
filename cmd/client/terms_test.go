package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestNoteTermsKeepsOnlyAMatchingBody checks that a swapped response is ignored
// and that an empty hash clears a text already on screen.
func TestNoteTermsKeepsOnlyAMatchingBody(t *testing.T) {
	text := "Bonjour"
	hash := termsDigest(text)
	swapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"text": "autre"})
	}))
	defer swapped.Close()
	c := &Client{}
	c.noteTerms(swapped.URL, hash)
	if c.termsHash != "" || c.termsText != "" {
		t.Fatalf("swapped text stored: %q %q", c.termsHash, c.termsText)
	}
	real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"text": text})
	}))
	defer real.Close()
	c.noteTerms(real.URL, hash)
	if c.termsHash != hash || c.termsText != text || !c.termsPending() {
		t.Fatalf("matching text: %q %q pending=%v", c.termsHash, c.termsText, c.termsPending())
	}
	c.noteTerms(real.URL, "")
	if c.termsHash != "" || c.termsText != "" || c.termsPending() {
		t.Fatal("empty hash should clear the terms")
	}
}

// TestTermsButtonSitsOnTheTitleLine checks the reread control is on the title
// row, and that the blocking dialog exists outside the status row.
func TestTermsButtonSitsOnTheTitleLine(t *testing.T) {
	start := strings.Index(homePage, `<div class="topbar">`)
	row := strings.Index(homePage, `<div class="status-row">`)
	if start < 0 || row < start {
		t.Fatal("title row should precede the status row")
	}
	head := homePage[start:row]
	if !strings.Contains(head, `class="brand"`) || !strings.Contains(head, `>f2f</h1>`) || !strings.Contains(head, `id="terms-open"`) {
		t.Fatalf("title row: %s", head)
	}
	if strings.Contains(homePage[row:row+800], `id="terms-open"`) {
		t.Fatal("terms button belongs on the title row")
	}
	if !strings.Contains(homePage, `id="terms-box"`) || !strings.Contains(homePage, `id="terms-accept"`) || !strings.Contains(homePage, "function paintTerms()") {
		t.Fatal("terms dialog missing")
	}
}

// TestReportsButtonSitsBesideTerms checks the moderator control is on the
// title row, in the user group to the left of Conditions, and that a
// member does not see it. Conditions stays the rightmost user button.
// The admin group is the other group and stays empty of these buttons.
func TestReportsButtonSitsBesideTerms(t *testing.T) {
	start := strings.Index(homePage, `<div class="topbar">`)
	row := strings.Index(homePage, `<div class="status-row">`)
	if start < 0 || row < start {
		t.Fatal("title row should precede the status row")
	}
	head := homePage[start:row]
	adminAt := strings.Index(head, `class="topbar-admin"`)
	userAt := strings.Index(head, `class="topbar-user"`)
	termsAt := strings.Index(head, `id="terms-open"`)
	reportsAt := strings.Index(head, `id="reports-open"`)
	if adminAt < 0 || userAt < adminAt || reportsAt < userAt || termsAt < reportsAt {
		t.Fatalf("reports belong left of Conditions, in the user group: %s", head)
	}
	if strings.Contains(head[adminAt:userAt], `id="reports-open"`) || strings.Contains(head[adminAt:userAt], `id="terms-open"`) {
		t.Fatal("user buttons belong in the user group")
	}
	if !strings.Contains(head, `id="reports-open" hidden`) {
		t.Fatal("reports button should start hidden")
	}
	if !strings.Contains(homePage, `id="reports-box"`) || !strings.Contains(homePage, "function paintReports()") {
		t.Fatal("reports dialog missing")
	}
	closeAt := strings.Index(homePage, `id="reports-close"`)
	listAt := strings.Index(homePage, `id="reports-list"`)
	if closeAt < 0 || listAt < closeAt || !strings.Contains(homePage, `class="ghost dialog-x"`) || !strings.Contains(homePage, `data-tip-key="reports_close"`) {
		t.Fatal("the close cross belongs in the header, above the report list")
	}
	if !strings.Contains(homePage, "state.moderator") || !strings.Contains(homePage, "state.theme_moderator") || !strings.Contains(homePage, "open.hidden = !(mod || themeMod)") {
		t.Fatal("reports button should stay hidden unless this peer moderates a community or the themes")
	}
	for _, needle := range []string{
		`data-report="ignore"`,
		`data-report="censor"`,
		`/wall-ignore`,
		`/template-ignore`,
		`T.report_censor_confirm`,
		`function reportCard`,
		`avatarMarkup(peer, '', community)`,
		`authorName(peer, stored, community)`,
		`renderWallBody(String(r.text))`,
		`T.reports_wall`,
		`T.reports_themes`,
		`'reports_line_post'`,
		`'reports_line_skin'`,
		`'reports_line_post_unknown'`,
		`'reports_line_skin_unknown'`,
		`function posterChip`,
		`function skinPreview`,
		`aspect-ratio`,
		`safePreviewImage`,
		`{author}`,
		`{uploader}`,
		`reports_uploader_unknown`,
		`function themeUploader`,
		`reportsPageSize = 8`,
		`<details`,
		`data-reports-more`,
		`topbar-admin:not(:has(button:not([hidden])))`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing %s", needle)
		}
	}
}

// TestTemplatePreviewRefusesABuiltin checks that light has no preview and
// that an uploaded id answers with an empty swatch when the server has no copy.
func TestTemplatePreviewRefusesABuiltin(t *testing.T) {
	c := &Client{}
	rec := httptest.NewRecorder()
	c.handleTemplatePreview(rec, httptest.NewRequest(http.MethodGet, "/template-preview?id=light", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("light: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	c.handleTemplatePreview(rec, httptest.NewRequest(http.MethodGet, "/template-preview?id=abcd1234abcd1234", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"image"`) {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
}

// TestTermsAcceptStoresTheHash checks that acceptance records the current
// hash and that a text which does not match that hash is refused.
func TestTermsAcceptStoresTheHash(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c := &Client{}
	c.termsHash = "abc"
	c.termsText = "hello"
	rec := httptest.NewRecorder()
	c.handleTermsAccept(rec, httptest.NewRequest(http.MethodPost, "/terms-accept", nil))
	if rec.Code != http.StatusConflict || c.config.TermsAccepted != "" {
		t.Fatalf("mismatch: %d %q", rec.Code, c.config.TermsAccepted)
	}
	c.termsHash = termsDigest("hello")
	rec = httptest.NewRecorder()
	c.handleTermsAccept(rec, httptest.NewRequest(http.MethodPost, "/terms-accept", nil))
	if rec.Code != http.StatusNoContent || c.config.TermsAccepted != c.termsHash {
		t.Fatalf("accept: %d %q", rec.Code, c.config.TermsAccepted)
	}
	if c.termsPending() {
		t.Fatal("accepted terms should not stay pending")
	}
}
