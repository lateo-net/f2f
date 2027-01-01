package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"f2f/internal/templates"
)

// TestCachedThemeStaysSelectableWithoutTheServer checks that a theme already
// retrieved can still be listed, chosen, and applied when the server is down.
func TestCachedThemeStaysSelectableWithoutTheServer(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "aabbccddeeff0011"
	css := "body { background: #123456; color: #eeeeee; }"
	if err := storeCachedTemplate(id, "nuit bleue", css, "10"); err != nil {
		t.Fatal(err)
	}

	c := &Client{config: Config{ServerURL: "http://127.0.0.1:1", TemplateID: "light"}}
	list := httptest.NewRecorder()
	c.handleTemplateList(list, httptest.NewRequest(http.MethodGet, "/templates", nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list status %d", list.Code)
	}
	var body struct {
		Templates  []map[string]string `json:"templates"`
		FromServer bool                `json:"from_server"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.FromServer {
		t.Fatal("a silent server should not be marked as answering")
	}
	found := false
	for _, row := range body.Templates {
		if row["id"] == id && row["name"] == "Nuit Bleue" {
			found = true
		}
	}
	if !found {
		t.Fatalf("cached theme missing from the offline list: %v", body.Templates)
	}

	set := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/set-template", strings.NewReader(`{"id":"`+id+`"}`))
	c.handleSetTemplate(set, req)
	if set.Code != http.StatusNoContent {
		t.Fatalf("set status %d: %s", set.Code, set.Body.String())
	}
	if c.config.TemplateID != id {
		t.Fatalf("selected %q", c.config.TemplateID)
	}
	got := c.templateCSS(c.config.ServerURL, id)
	if !strings.Contains(got, "#123456") {
		t.Fatalf("offline css %q", got)
	}
}

// TestUnknownThemeIsRefusedWhenTheServerIsDown checks that a theme never
// retrieved cannot be selected just because its id is typed.
func TestUnknownThemeIsRefusedWhenTheServerIsDown(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c := &Client{config: Config{ServerURL: "http://127.0.0.1:1", TemplateID: "light"}}
	set := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/set-template", strings.NewReader(`{"id":"aabbccddeeff0011"}`))
	c.handleSetTemplate(set, req)
	if set.Code != http.StatusConflict {
		t.Fatalf("status %d", set.Code)
	}
	if c.config.TemplateID != "light" {
		t.Fatalf("selection changed to %q", c.config.TemplateID)
	}
}

// TestTemplateCSSKeepsTheLocalCopyWhenTheServerIsSilent checks the page still
// receives the stylesheet of the theme already retrieved.
func TestTemplateCSSKeepsTheLocalCopyWhenTheServerIsSilent(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "1122334455667788"
	if err := storeCachedTemplate(id, "Asimov", "body { color: #e4c56a; }", "4"); err != nil {
		t.Fatal(err)
	}
	c := &Client{}
	got := c.templateCSS("http://127.0.0.1:1", id)
	if !strings.Contains(got, "#e4c56a") {
		t.Fatalf("css %q", got)
	}
}

// TestTemplateCSSUsesTheLocalCopyWithoutAskingTheServer checks a theme already
// retrieved is applied from that copy, without downloading it again.
func TestTemplateCSSUsesTheLocalCopyWithoutAskingTheServer(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "99aabbccddeeff00"
	css := "body { color: #abcdef; }"
	if err := storeCachedTemplate(id, "Army", css, "2"); err != nil {
		t.Fatal(err)
	}
	fetches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &Client{}
	got := c.templateCSS(srv.URL, id)
	if !strings.Contains(got, "#abcdef") {
		t.Fatalf("css %q", got)
	}
	if fetches != 0 {
		t.Fatalf("server reads %d", fetches)
	}
	if _, ok := loadCachedTemplate(id); !ok {
		t.Fatal("local copy was dropped")
	}
}

// TestTemplateCSSFetchesWhenTheLocalCopyIsMissing checks a theme that was
// never retrieved is downloaded and then kept.
func TestTemplateCSSFetchesWhenTheLocalCopyIsMissing(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "99aabbccddeeff00"
	css := "body { color: #abcdef; }"
	fetches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		json.NewEncoder(w).Encode(map[string]string{"id": id, "name": "Army", "css": css})
	}))
	defer srv.Close()
	c := &Client{}
	got := c.templateCSS(srv.URL, id)
	if !strings.Contains(got, "#abcdef") {
		t.Fatalf("css %q", got)
	}
	if fetches != 1 {
		t.Fatalf("server reads %d", fetches)
	}
	cached, ok := loadCachedTemplate(id)
	if !ok || cached.CSS != css {
		t.Fatalf("cached %+v ok=%v", cached, ok)
	}
}

// TestTemplateCSSDropsAThemeTheServerRemoved checks a 404 is not applied
// when this client has no local copy.
func TestTemplateCSSDropsAThemeTheServerRemoved(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "99aabbccddeeff00"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &Client{}
	if got := c.templateCSS(srv.URL, id); got != "" {
		t.Fatalf("removed theme still applied: %q", got)
	}
}

// TestListedThemesAreKeptForLater checks that a successful list downloads
// each stylesheet so the theme can be chosen after the server stops.
func TestListedThemesAreKeptForLater(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "abcdef0123456789"
	css := "body { background: #101820; }"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/templates":
			json.NewEncoder(w).Encode(map[string]any{
				"templates": []map[string]string{
					{"id": "light", "name": "light"},
					{"id": "dark", "name": "dark"},
					{"id": id, "name": "Army", "created_at": "8"},
				},
			})
		case "/v1/template":
			json.NewEncoder(w).Encode(map[string]string{"id": id, "name": "Army", "css": css})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL}}
	list := httptest.NewRecorder()
	c.handleTemplateList(list, httptest.NewRequest(http.MethodGet, "/templates", nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list status %d", list.Code)
	}
	cached, ok := loadCachedTemplate(id)
	if !ok || cached.CSS != css || cached.CreatedAt != "8" {
		t.Fatalf("cached %+v ok=%v", cached, ok)
	}

	c.config.ServerURL = "http://127.0.0.1:1"
	offline := httptest.NewRecorder()
	c.handleTemplateList(offline, httptest.NewRequest(http.MethodGet, "/templates", nil))
	var body struct {
		Templates []map[string]string `json:"templates"`
	}
	if err := json.Unmarshal(offline.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range body.Templates {
		if row["id"] == id {
			found = true
		}
	}
	if !found {
		t.Fatal("listed theme was not kept for the offline menu")
	}
}

// TestListedThemeRefreshesCopyWithoutRevisionMetadata checks that a local copy
// without revision metadata is verified instead of being stamped as current.
func TestListedThemeRefreshesCopyWithoutRevisionMetadata(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "abcdef0123456789"
	oldCSS := "body { background: #101820; }"
	newCSS := "body { background: #203040; }"
	if err := storeCachedTemplate(id, "Army", oldCSS, ""); err != nil {
		t.Fatal(err)
	}
	fetches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/templates":
			json.NewEncoder(w).Encode(map[string]any{
				"templates": []map[string]string{
					{"id": id, "name": "Army", "created_at": "8", "version": "7"},
				},
			})
		case "/v1/template":
			fetches++
			json.NewEncoder(w).Encode(map[string]string{
				"id": id, "name": "Army", "css": newCSS, "created_at": "8", "version": "7",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL}}
	list := httptest.NewRecorder()
	c.handleTemplateList(list, httptest.NewRequest(http.MethodGet, "/templates", nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list status %d", list.Code)
	}
	if fetches != 1 {
		t.Fatalf("stylesheet downloads %d, want one verification", fetches)
	}
	cached, ok := loadCachedTemplate(id)
	if !ok || cached.CSS != newCSS || cached.CreatedAt != "8" || cached.Version != "7" {
		t.Fatalf("cached %+v ok=%v", cached, ok)
	}
}

// TestListedThemeSameTimestampVersionChangeDownloads checks that a CSS-only
// save in the same second cannot leave an older cached stylesheet in use.
func TestListedThemeSameTimestampVersionChangeDownloads(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "abcdef0123456789"
	oldCSS := "body { background: #101820; }"
	newCSS := "body { background: #203040; }"
	if err := storeCachedTemplateVersion(id, "Army", oldCSS, "8", "1"); err != nil {
		t.Fatal(err)
	}
	fetches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/templates":
			json.NewEncoder(w).Encode(map[string]any{
				"templates": []map[string]string{
					{"id": id, "name": "Army", "created_at": "8", "version": "2"},
				},
			})
		case "/v1/template":
			fetches++
			json.NewEncoder(w).Encode(map[string]string{
				"id": id, "name": "Army", "css": newCSS, "created_at": "8", "version": "2",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL}}
	c.rememberListedTemplates(srv.URL, []map[string]string{
		{"id": id, "name": "Army", "created_at": "8", "version": "2"},
	})
	if fetches != 1 {
		t.Fatalf("stylesheet downloads %d, want one", fetches)
	}
	cached, ok := loadCachedTemplate(id)
	if !ok || cached.CSS != newCSS || cached.CreatedAt != "8" || cached.Version != "2" {
		t.Fatalf("cached %+v ok=%v", cached, ok)
	}
}

// TestActiveThemeSameTimestampVersionChangeDownloads checks the active-theme
// refresh path as well as the catalog cache path.
func TestActiveThemeSameTimestampVersionChangeDownloads(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "abcdef0123456789"
	oldCSS := "body { background: #101820; }"
	newCSS := "body { background: #203040; }"
	if err := storeCachedTemplateVersion(id, "Army", oldCSS, "8", "1"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/templates":
			json.NewEncoder(w).Encode(map[string]any{
				"templates": []map[string]string{
					{"id": id, "name": "Army", "created_at": "8", "version": "2"},
				},
			})
		case "/v1/template":
			json.NewEncoder(w).Encode(map[string]string{
				"id": id, "name": "Army", "css": newCSS, "created_at": "8", "version": "2",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL, TemplateID: id}, serverOK: true}
	c.noteTemplateStamp(id, escapeTemplateCSS(oldCSS))
	before := c.templateStamp
	if !c.refreshActiveTemplate() {
		t.Fatal("active theme refresh failed")
	}
	if c.templateStamp == before {
		t.Fatal("same-date version change did not change the active stylesheet")
	}
	cached, ok := loadCachedTemplate(id)
	if !ok || cached.CSS != newCSS || cached.Version != "2" {
		t.Fatalf("cached %+v ok=%v", cached, ok)
	}
}

// TestRemoteTemplateRejectsMismatchedID checks that a response for another
// theme cannot be stored under the requested theme id.
func TestRemoteTemplateRejectsMismatchedID(t *testing.T) {
	const id = "abcdef0123456789"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"id": "1111111111111111", "css": "body { color: #111111; }"})
	}))
	defer srv.Close()
	c := &Client{}
	if _, code, err := c.fetchRemoteTemplate(srv.URL, id); err == nil || code != http.StatusOK {
		t.Fatalf("mismatched response code=%d err=%v", code, err)
	}
}

// TestActiveThemeUpdatesWhenTheServerHasANewerSave checks a newer date
// downloads the stylesheet and changes the stamp the page watches.
func TestActiveThemeUpdatesWhenTheServerHasANewerSave(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "abcdef0123456789"
	oldCSS := "body { background: #101820; }"
	newCSS := "body { background: #203040; }"
	if err := storeCachedTemplate(id, "Army", oldCSS, "8"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/templates":
			json.NewEncoder(w).Encode(map[string]any{
				"templates": []map[string]string{
					{"id": id, "name": "Army", "created_at": "9"},
				},
			})
		case "/v1/template":
			json.NewEncoder(w).Encode(map[string]string{"id": id, "name": "Army", "css": newCSS})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL, TemplateID: id}, serverOK: true}
	c.noteTemplateStamp(id, escapeTemplateCSS(oldCSS))
	before := c.templateStamp
	c.refreshActiveTemplate()
	if c.templateStamp == before {
		t.Fatal("a newer stylesheet should change the stamp")
	}
	cached, ok := loadCachedTemplate(id)
	if !ok || cached.CSS != newCSS || cached.CreatedAt != "9" {
		t.Fatalf("cached %+v ok=%v", cached, ok)
	}
	if c.config.TemplateID != id {
		t.Fatalf("selection %q", c.config.TemplateID)
	}
}

// TestActiveThemeStaysWhenTheSaveIsUnchanged checks the same date does not
// download the stylesheet again or change the stamp.
func TestActiveThemeStaysWhenTheSaveIsUnchanged(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "abcdef0123456789"
	css := "body { background: #101820; }"
	if err := storeCachedTemplate(id, "Army", css, "8"); err != nil {
		t.Fatal(err)
	}
	fetches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/template" {
			fetches++
		}
		if r.URL.Path != "/v1/templates" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"templates": []map[string]string{
				{"id": id, "name": "Army", "created_at": "8"},
			},
		})
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL, TemplateID: id}, serverOK: true}
	c.noteTemplateStamp(id, escapeTemplateCSS(css))
	before := c.templateStamp
	c.refreshActiveTemplate()
	if fetches != 0 {
		t.Fatalf("stylesheet downloads %d", fetches)
	}
	if c.templateStamp != before {
		t.Fatal("an unchanged theme should keep the stamp")
	}
}

// TestActiveThemeReturnsToLightWhenTheServerNoLongerListsIt checks a theme
// removed from the server leaves the page on the original appearance.
func TestActiveThemeReturnsToLightWhenTheServerNoLongerListsIt(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "abcdef0123456789"
	if err := storeCachedTemplate(id, "Army", "body { color: #111111; }", "8"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/templates" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"templates": []map[string]string{
				{"id": "light", "name": "light"},
				{"id": "dark", "name": "dark"},
			},
		})
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL, TemplateID: id}}
	if !c.refreshActiveTemplate() {
		t.Fatal("catalog read failed")
	}
	if c.config.TemplateID != "light" {
		t.Fatalf("selection %q", c.config.TemplateID)
	}
}

// TestActiveThemeFollowsANewerCopyOfTheSameName checks a replaced id becomes
// the selected theme when the server lists a newer copy.
func TestActiveThemeFollowsANewerCopyOfTheSameName(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	oldID := "1111111111111111"
	newID := "2222222222222222"
	if err := storeCachedTemplate(oldID, "Army", "body { color: #111111; }", "3"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/templates":
			json.NewEncoder(w).Encode(map[string]any{
				"templates": []map[string]string{
					{"id": newID, "name": "Army", "created_at": "20"},
					{"id": oldID, "name": "Army", "created_at": "3"},
				},
			})
		case "/v1/template":
			if r.URL.Query().Get("id") != newID {
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"id": newID, "name": "Army", "css": "body { color: #222222; }"})
		case "/v1/templates/drop":
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL, TemplateID: oldID}, serverOK: true}
	c.noteTemplateStamp(oldID, escapeTemplateCSS("body { color: #111111; }"))
	c.refreshActiveTemplate()
	if c.config.TemplateID != newID {
		t.Fatalf("selection %q", c.config.TemplateID)
	}
	if _, ok := loadCachedTemplate(newID); !ok {
		t.Fatal("newer copy was not kept")
	}
}

// TestActiveThemeFollowsUploadedWasteToTheBuiltin checks that a previously
// uploaded Waste is retargeted to the shipped appearance.
func TestActiveThemeFollowsUploadedWasteToTheBuiltin(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	oldID := "aabbccddeeff0011"
	if err := storeCachedTemplate(oldID, "Waste", "body { color: #ece8dd; }", "3"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/templates":
			json.NewEncoder(w).Encode(map[string]any{
				"templates": []map[string]string{
					{"id": "light", "name": "light"},
					{"id": "dark", "name": "dark"},
					{"id": "waste", "name": "waste"},
					{"id": oldID, "name": "Waste", "created_at": "3"},
				},
			})
		case "/v1/templates/drop":
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL, TemplateID: oldID}, serverOK: true}
	c.refreshActiveTemplate()
	if c.config.TemplateID != "waste" {
		t.Fatalf("selection %q", c.config.TemplateID)
	}
	if _, ok := loadCachedTemplate(oldID); ok {
		t.Fatal("uploaded Waste copy should be dropped")
	}
	css := c.templateCSS(srv.URL, "waste")
	if !strings.Contains(css, `url("data:image/jpeg;base64,`) {
		t.Fatal("shipped Waste stylesheet missing")
	}
}

// TestCachedThemeRefusesADangerousStylesheet checks a local file cannot
// inject a stylesheet the sanitizer would reject.
func TestCachedThemeRefusesADangerousStylesheet(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "deadbeefdeadbeef"
	if err := storeCachedTemplate(id, "Bad", "body { background: url(https://example.com/x.png); }", "1"); err == nil {
		t.Fatal("remote image should be refused")
	}
	path, ok := cachedTemplatePath(id)
	if !ok {
		t.Fatal("id")
	}
	if err := os.MkdirAll(cachedTemplateDir(), 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cachedTemplate{ID: id, Name: "Bad", CSS: "body { width: expression(alert(1)); }"})
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadCachedTemplate(id); ok {
		t.Fatal("dangerous local stylesheet was accepted")
	}
	if templates.ValidTemplateID("../etc") {
		t.Fatal("path id accepted")
	}
}

// waitThemeRev waits until the client has compared rev, or fails the test.
func waitThemeRev(t *testing.T, c *Client, rev string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		done := c.sawThemeRev && c.themeRev == rev && !c.themeRevBusy
		c.mu.Unlock()
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("theme revision %q was not compared", rev)
}

// TestThemeRevisionReadsTheCatalogOnlyWhenItChanges checks the client reads
// the theme list on the first announcement and on a later change, and that
// the same revision does not start another read.
func TestThemeRevisionReadsTheCatalogOnlyWhenItChanges(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "abcdef0123456789"
	css := "body { background: #101820; }"
	if err := storeCachedTemplate(id, "Army", css, "8"); err != nil {
		t.Fatal(err)
	}
	var lists atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/templates" {
			http.NotFound(w, r)
			return
		}
		lists.Add(1)
		json.NewEncoder(w).Encode(map[string]any{
			"templates": []map[string]string{
				{"id": id, "name": "Army", "created_at": "8"},
			},
		})
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL, TemplateID: id}}
	c.noteTemplateStamp(id, escapeTemplateCSS(css))
	c.noteThemeRev("")
	c.noteThemeRev("rev-one")
	waitThemeRev(t, c, "rev-one")
	if lists.Load() != 1 {
		t.Fatalf("first announcement lists %d", lists.Load())
	}
	c.noteThemeRev("rev-one")
	time.Sleep(50 * time.Millisecond)
	if lists.Load() != 1 {
		t.Fatalf("same revision lists %d", lists.Load())
	}
	c.noteThemeRev("rev-two")
	waitThemeRev(t, c, "rev-two")
	if lists.Load() != 2 {
		t.Fatalf("changed revision lists %d", lists.Load())
	}
}

// TestThemeRevisionRetriesAfterAFailedCatalogRead checks a failed list is
// not remembered, so the next announcement reads the versions again.
func TestThemeRevisionRetriesAfterAFailedCatalogRead(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	id := "abcdef0123456789"
	if err := storeCachedTemplate(id, "Army", "body { color: #111111; }", "8"); err != nil {
		t.Fatal(err)
	}
	var fail atomic.Bool
	fail.Store(true)
	var lists atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/templates" {
			http.NotFound(w, r)
			return
		}
		lists.Add(1)
		if fail.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"templates": []map[string]string{
				{"id": id, "name": "Army", "created_at": "8"},
			},
		})
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL, TemplateID: id}}
	c.noteThemeRev("rev-one")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		busy := c.themeRevBusy
		seen := c.sawThemeRev
		c.mu.Unlock()
		if !busy && lists.Load() > 0 {
			if seen {
				t.Fatal("a failed catalog read was remembered")
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if lists.Load() == 0 {
		t.Fatal("failed catalog was not read")
	}
	fail.Store(false)
	c.noteThemeRev("rev-one")
	waitThemeRev(t, c, "rev-one")
	if lists.Load() < 2 {
		t.Fatalf("retry lists %d", lists.Load())
	}
}

// TestTemplateListWaitsForTheReadAlreadyRunning checks that a second list
// request does not open another server read while the first is still waiting.
func TestTemplateListWaitsForTheReadAlreadyRunning(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	var lists atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/templates" {
			http.NotFound(w, r)
			return
		}
		if lists.Add(1) == 1 {
			close(started)
			<-release
		}
		json.NewEncoder(w).Encode(map[string]any{
			"templates": []map[string]string{
				{"id": "light", "name": "light"},
				{"id": "dark", "name": "dark"},
			},
		})
	}))
	defer srv.Close()

	c := &Client{config: Config{ServerURL: srv.URL}}
	first := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		c.handleTemplateList(first, httptest.NewRequest(http.MethodGet, "/templates", nil))
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first list read did not start")
	}
	second := httptest.NewRecorder()
	secondDone := make(chan struct{})
	go func() {
		c.handleTemplateList(second, httptest.NewRequest(http.MethodGet, "/templates", nil))
		close(secondDone)
	}()
	time.Sleep(50 * time.Millisecond)
	if lists.Load() != 1 {
		t.Fatalf("overlapping list reads %d", lists.Load())
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("first list read did not finish")
	}
	select {
	case <-secondDone:
	case <-time.After(2 * time.Second):
		t.Fatal("second list read did not finish")
	}
	if lists.Load() != 1 {
		t.Fatalf("server list reads %d", lists.Load())
	}
	if first.Code != http.StatusOK || second.Code != http.StatusOK {
		t.Fatalf("status %d %d", first.Code, second.Code)
	}
	if first.Body.String() != second.Body.String() {
		t.Fatal("the waiting caller should reuse the same list")
	}
}

// TestStaleThemeRefreshCannotPublishIntoNewServer checks the generation guard
// at the final theme publication after a catalog response has arrived.
func TestStaleThemeRefreshCannotPublishIntoNewServer(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/templates" {
			http.NotFound(w, r)
			return
		}
		close(started)
		<-release
		json.NewEncoder(w).Encode(map[string]any{"templates": []map[string]string{}})
	}))
	defer srv.Close()

	const id = "abcdef0123456789"
	c := &Client{config: Config{ServerURL: srv.URL, TemplateID: id}, themeGeneration: 1}
	c.templateStamp = "original-stamp"
	done := make(chan bool, 1)
	go func() {
		done <- c.refreshActiveTemplateForConfig(srv.URL, 1)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("theme catalog request did not start")
	}

	// Simulate the server replacement at the configuration boundary. The
	// generation guard must reject the response even if a caller bypasses the
	// normal templateServerMu serialization.
	c.mu.Lock()
	c.config.ServerURL = "http://new-server.invalid"
	c.resetThemeForServerLocked()
	c.mu.Unlock()
	close(release)
	select {
	case ok := <-done:
		if ok {
			t.Fatal("stale theme refresh reported a successful publication")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stale theme refresh did not finish")
	}
	c.mu.RLock()
	selected := c.config.TemplateID
	stamp := c.templateStamp
	c.mu.RUnlock()
	if selected != id || stamp != "original-stamp" {
		t.Fatalf("stale theme response changed the new server state: id=%q stamp=%q", selected, stamp)
	}
}
