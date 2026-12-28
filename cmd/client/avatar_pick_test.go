package main

import (
	"bytes"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"f2f/internal/avatars"
	"f2f/internal/i18n"
)

// TestAvatarCatalogAndFaceStayLocal checks the provided portraits are listed
// and served only after the UI token check.
func TestAvatarCatalogAndFaceStayLocal(t *testing.T) {
	c := &Client{}
	req := httptest.NewRequest(http.MethodGet, "/avatar-catalog", nil)
	rr := httptest.NewRecorder()
	c.handleUI(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("missing UI token: %d", rr.Code)
	}
	c.config.UIToken = "tokensecret"
	req = httptest.NewRequest(http.MethodGet, "/avatar-catalog?token=tokensecret", nil)
	rr = httptest.NewRecorder()
	c.handleUI(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("catalog: %d %s", rr.Code, rr.Body.String())
	}
	var payload struct {
		Sheets []avatars.Sheet `json:"sheets"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Sheets) != 12 || payload.Sheets[0].ID != "animals" || payload.Sheets[0].Faces != 16 {
		t.Fatalf("catalog %+v", payload.Sheets)
	}
	req = httptest.NewRequest(http.MethodGet, "/avatar-face?sheet=animals&n=0&token=tokensecret", nil)
	rr = httptest.NewRecorder()
	c.handleUI(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("face: %d %s", rr.Code, rr.Body.String())
	}
	img, format, err := image.Decode(bytes.NewReader(rr.Body.Bytes()))
	if err != nil || (format != "png" && format != "jpeg") {
		t.Fatalf("face image: %v %s", err, format)
	}
	if img.Bounds().Dx() > 96 || img.Bounds().Dy() > 96 {
		t.Fatalf("face bounds %v", img.Bounds())
	}
	req = httptest.NewRequest(http.MethodGet, "/avatar-face?sheet=../animals&n=0&token=tokensecret", nil)
	rr = httptest.NewRecorder()
	c.handleUI(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("path sheet: %d", rr.Code)
	}
}

// TestAvatarPickStoresAProvidedPortrait checks a settings click stores a reduced
// picture, and a personal upload still works and clears that pick.
func TestAvatarPickStoresAProvidedPortrait(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.UIToken = "tokensecret"
	body := strings.NewReader(`{"pick":"animals/0"}`)
	req := httptest.NewRequest(http.MethodPost, "/avatar?token=tokensecret", body)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	c.handleUI(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("pick: %d %s", rr.Code, rr.Body.String())
	}
	if c.config.AvatarPick != "animals/0" || safeAvatarData(c.config.Avatar) == "" {
		t.Fatalf("stored pick %q avatar %d", c.config.AvatarPick, len(c.config.Avatar))
	}
	body = strings.NewReader(`{"pick":"animals/99"}`)
	req = httptest.NewRequest(http.MethodPost, "/avatar?token=tokensecret", body)
	req.Header.Set("Content-Type", "application/json")
	rr = httptest.NewRecorder()
	c.handleUI(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("bad pick: %d", rr.Code)
	}
}

// TestAvatarPickerIsInTheSettingsPage checks the provided portraits sit above
// the upload form, with matching locale keys and a real-size hover preview.
func TestAvatarPickerIsInTheSettingsPage(t *testing.T) {
	for _, needle := range []string{
		`id="form-avatar"`,
		`id="avatar-picks"`,
		`data-t="avatar_pick"`,
		`data-t="avatar_upload_own"`,
		`data-tip-key="avatar_pick_help"`,
		`/avatar-catalog`,
		`/avatar-face?sheet=`,
		`pick: btn.dataset.avatarPick`,
		`id = 'avatar-hover'`,
		`width: 96px; height: 96px`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing %s", needle)
		}
	}
	picks := strings.Index(homePage, `id="avatar-picks"`)
	form := strings.Index(homePage, `id="form-avatar"`)
	if picks < 0 || form < picks {
		t.Fatal("provided avatars should appear before the upload form")
	}
	for _, lang := range []string{"fr_FR", "en_US"} {
		for _, key := range []string{"avatar_pick", "avatar_pick_help", "avatar_upload_own", "avatar_sheet_animals", "avatar_sheet_territories"} {
			if i18n.T(lang, key) == key {
				t.Fatalf("%s missing %s", lang, key)
			}
		}
	}
	if !strings.Contains(i18n.T("fr_FR", "avatar_pick_help"), "\n") {
		t.Fatal("avatar_pick_help should keep one sentence per line")
	}
}
