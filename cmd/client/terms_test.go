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

// TestTopbarActionZones checks the three logical action groups: moderation,
// voice, then Documentation and Conditions. The groups have no visible frame.
func TestTopbarActionZones(t *testing.T) {
	start := strings.Index(homePage, `<div class="topbar">`)
	row := strings.Index(homePage, `<div class="status-row">`)
	if start < 0 || row < start {
		t.Fatal("title row should precede the status row")
	}
	head := homePage[start:row]
	adminAt := strings.Index(head, `class="topbar-admin"`)
	voiceAt := strings.Index(head, `class="topbar-voice"`)
	userAt := strings.Index(head, `class="topbar-user"`)
	termsAt := strings.Index(head, `id="terms-open"`)
	reportsAt := strings.Index(head, `id="reports-open"`)
	exposureAt := strings.Index(head, `id="exposure-open"`)
	docsAt := strings.Index(head, `id="docs-link"`)
	if adminAt < 0 || voiceAt < adminAt || userAt < voiceAt || exposureAt < adminAt || reportsAt < exposureAt || reportsAt > voiceAt || docsAt < userAt || termsAt < docsAt {
		t.Fatalf("topbar zones are out of order: %s", head)
	}
	adminZone := head[adminAt:voiceAt]
	voiceZone := head[voiceAt:userAt]
	userZone := head[userAt:]
	if !strings.Contains(adminZone, `id="exposure-open"`) || !strings.Contains(adminZone, `id="reports-open"`) || !strings.Contains(voiceZone, `href="/voice"`) ||
		!strings.Contains(userZone, `id="docs-link"`) || !strings.Contains(userZone, `id="terms-open"`) {
		t.Fatalf("buttons are not in their logical zones: %s", head)
	}
	if strings.Contains(adminZone, `id="docs-link"`) || strings.Contains(userZone, `id="reports-open"`) || strings.Contains(userZone, `id="exposure-open"`) {
		t.Fatal("moderation and user buttons must stay in separate zones")
	}
	if !strings.Contains(head, `id="reports-open" hidden`) || !strings.Contains(head, `id="exposure-open" hidden`) {
		t.Fatal("moderator buttons should start hidden")
	}
	if !strings.Contains(homePage, `id="exposure-box"`) || !strings.Contains(homePage, "function paintExposure()") || !strings.Contains(homePage, `T.exposure_high`) {
		t.Fatal("exposure dialog missing")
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
	if !strings.Contains(homePage, "function paintAttention") || !strings.Contains(homePage, "paintAttention(open, pending, reportsOpen)") || !strings.Contains(homePage, "paintAttention(open, show, exposureOpen)") {
		t.Fatal("reports and warnings buttons should stand out while items remain")
	}
	attentionAt := strings.Index(homePage, "paintAttention(open, pending, reportsOpen)")
	closedAt := strings.Index(homePage, "if (!reportsOpen) return;")
	if attentionAt < 0 || closedAt < attentionAt {
		t.Fatal("the reports button should be marked even while the window is closed")
	}
	if !strings.Contains(homePage, "--attention: var(--bot-switch-active, #0b57d0)") || !strings.Contains(homePage, ".attention {\n  border-color: var(--attention) !important;\n}") || !strings.Contains(homePage, ".attention:not(.attention-seen)") || !strings.Contains(homePage, "@keyframes attention-pulse") || !strings.Contains(homePage, "color-mix(in srgb, var(--attention) 64%, transparent)") || !strings.Contains(homePage, "prefers-reduced-motion: reduce") {
		t.Fatal("the reusable attention class should follow the theme accent and pulse, and reduced motion should keep the border")
	}
	if strings.Contains(homePage, ".attention {\n  background:") || strings.Contains(homePage, "border-color: #c2410c !important") || strings.Contains(homePage, "#reports-open.attention") || strings.Contains(homePage, "#exposure-open.attention") {
		t.Fatal("attention styling should stay on the reusable class and leave the theme background")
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
		`.topbar-voice { margin-right: .75rem; }`,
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
