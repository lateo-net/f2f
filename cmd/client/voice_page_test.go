package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"f2f/internal/protocol"
)

// TestVoicePageRequiresAuthentication checks that the standalone controller is
// behind the same local UI token as the rest of the interface.
func TestVoicePageRequiresAuthentication(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.UIToken = "tokensecret"
	rec := httptest.NewRecorder()
	c.handleUI(rec, httptest.NewRequest(http.MethodGet, "/voice", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: %d, want 401", rec.Code)
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/voice?token=tokensecret", nil)
	c.handleUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated page: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"RTCPeerConnection", "getUserMedia", "voice_title"} {
		if !strings.Contains(body, want) {
			t.Fatalf("page does not contain %q", want)
		}
	}
	if strings.Contains(body, "__VOICE_JS__") {
		t.Fatal("script placeholder was not replaced")
	}
	if strings.Contains(body, "__TEXTS__") {
		t.Fatal("translation placeholder was not replaced")
	}
}

// TestVoicePageUsesSelectedLanguage checks that the browser controller gets the
// same translations as the main interface.
func TestVoicePageUsesSelectedLanguage(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.UIToken = "tokensecret"
	c.config.Language = "en_US"
	rec := httptest.NewRecorder()
	c.handleUI(rec, httptest.NewRequest(http.MethodGet, "/voice?token=tokensecret", nil))
	if rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Private call") || !strings.Contains(rec.Body.String(), "Back to interface") {
		t.Fatal("English voice page texts are missing")
	}
}

// TestVoicePageDoesNotEmbedSecrets checks that rendering the page never inserts
// community credentials, the peer key, or TURN credentials into the HTML.
func TestVoicePageDoesNotEmbedSecrets(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.UIToken = "tokensecret"
	c.config.Language = "fr_FR"
	c.config.PrivateKey = "private-key-must-not-appear"
	c.config.Communities = []CommunityConfig{{Name: "private", Secret: "community-secret-must-not-appear", ID: strings.Repeat("a", 64)}}
	c.config.VoiceICEServers = []VoiceICEServer{{URLs: []string{"turn:turn.example.org"}, Username: "ice-user-must-not-appear", Credential: "ice-credential-must-not-appear"}}
	rec := httptest.NewRecorder()
	c.handleUI(rec, httptest.NewRequest(http.MethodGet, "/voice?token=tokensecret", nil))
	if rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	for _, secret := range []string{"private-key-must-not-appear", "community-secret-must-not-appear", "ice-user-must-not-appear", "ice-credential-must-not-appear"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("page embedded secret %q", secret)
		}
	}
}

// TestVoicePageRejectsNonGET checks the standalone page method boundary.
func TestVoicePageRejectsNonGET(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.UIToken = "tokensecret"
	rec := httptest.NewRecorder()
	c.handleUI(rec, httptest.NewRequest(http.MethodPost, "/voice?token=tokensecret", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /voice: %d, want 405", rec.Code)
	}
}

// TestVoicePageRequiresActivePMAcceptance checks that an incoming call cannot
// authorize WebRTC signaling before the user explicitly accepts it.
func TestVoicePageRequiresActivePMAcceptance(t *testing.T) {
	if !strings.Contains(voicePageJS, "(pmCall !== call || !call.active)") {
		t.Fatal("PM signaling must require an active, explicitly accepted call")
	}
	if strings.Contains(voicePageJS, "pmCall !== call && incomingPM !== call") {
		t.Fatal("incoming PM calls must not authorize WebRTC signaling")
	}
}

// TestVoiceRoomResponseIncludesCallID checks the browser room mesh identifier.
func TestVoiceRoomResponseIncludesCallID(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	communityID := strings.Repeat("a", 64)
	secret := "a test community secret with enough entropy"
	c.config.UIToken = "tokensecret"
	c.config.Communities = []CommunityConfig{{Name: "voice", Secret: secret, ID: communityID}}
	c.setVoiceMetadata(protocol.VoiceMetadataHybrid)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/voice/room?community="+communityID+"&token=tokensecret", nil)
	c.handleUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("room response: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"call_id":"`+protocol.VoiceRoomCallID(communityID)+`"`) {
		t.Fatalf("room response has no stable call ID: %s", rec.Body.String())
	}
}

// TestHomePageLinksVoiceController checks discoverability and its place between
// the moderation and user action zones without changing the tab order.
func TestHomePageLinksVoiceController(t *testing.T) {
	if !strings.Contains(homePage, `href="/voice"`) || !strings.Contains(homePage, `data-t="voice_title"`) {
		t.Fatal("main interface has no link to the voice controller")
	}
	adminAt := strings.Index(homePage, `class="topbar-admin"`)
	voiceAt := strings.Index(homePage, `class="topbar-voice"`)
	userAt := strings.Index(homePage, `class="topbar-user"`)
	if adminAt < 0 || voiceAt < adminAt || userAt < voiceAt {
		t.Fatal("voice link is not between the moderation and user zones")
	}
	if !strings.Contains(homePage[voiceAt:userAt], `id="voice-link"`) {
		t.Fatal("voice link is outside its logical zone")
	}
}
