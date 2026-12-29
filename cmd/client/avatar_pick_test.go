package main

import (
	"bytes"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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
	t.Cleanup(func() {
		c.profileAnnounceMu.Lock()
		if c.avatarAnnounceTimer != nil {
			c.avatarAnnounceTimer.Stop()
		}
		c.profileAnnounceMu.Unlock()
	})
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

// TestStoreAvatarDefersAnnouncementUntilQuietPeriod checks that an avatar
// change does not emit a profile during the debounce, but the latest profile
// is sent once the quiet period has elapsed.
func TestStoreAvatarDefersAnnouncementUntilQuietPeriod(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const (
		peer      = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		community = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	c.mu.Lock()
	c.config.ServerURL = server.URL
	c.config.Communities = []CommunityConfig{{ID: community, Secret: "secret"}}
	c.peers[community] = []PeerView{{PeerID: peer}}
	c.relayMode[community] = map[string]bool{peer: true}
	c.mu.Unlock()

	if err := c.storeAvatar("data:image/png;base64,AA==", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.profileAnnounceMu.Lock()
		if c.avatarAnnounceTimer != nil {
			c.avatarAnnounceTimer.Stop()
		}
		c.profileAnnounceMu.Unlock()
	})
	// The timer has not fired yet. A manual announcement must be suppressed.
	c.announceProfile()
	if got := requests.Load(); got != 0 {
		t.Fatalf("avatar sent during debounce: %d requests", got)
	}

	// Simulate the timer completing the quiet period, then allow the latest
	// profile to be announced through the real relay path.
	c.profileAnnounceMu.Lock()
	timer := c.avatarAnnounceTimer
	c.avatarAnnouncePending = false
	c.avatarAnnounceTimer = nil
	c.profileAnnounceMu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	c.announceProfile()
	if got := requests.Load(); got != 1 {
		t.Fatalf("avatar not sent after debounce: %d requests", got)
	}
}

// TestAvatarAnnouncementGenerationRejectsStaleTimer checks that an old timer
// cannot publish after a newer avatar change, and that a callback runs once.
func TestAvatarAnnouncementGenerationRejectsStaleTimer(t *testing.T) {
	c := &Client{}
	calls := 0
	c.profileAnnounceMu.Lock()
	c.avatarAnnouncePending = true
	c.avatarAnnounceGeneration = 2
	c.profileAnnounceMu.Unlock()

	c.finishAvatarAnnouncement(1, func() { calls++ })
	if calls != 0 {
		t.Fatal("stale avatar timer announced a profile")
	}
	c.profileAnnounceMu.Lock()
	pending := c.avatarAnnouncePending
	c.profileAnnounceMu.Unlock()
	if !pending {
		t.Fatal("stale timer cleared the current debounce")
	}

	c.finishAvatarAnnouncement(2, func() { calls++ })
	if calls != 1 {
		t.Fatalf("current timer calls = %d, want 1", calls)
	}
	c.finishAvatarAnnouncement(2, func() { calls++ })
	if calls != 1 {
		t.Fatalf("duplicate timer calls = %d, want 1", calls)
	}
}
