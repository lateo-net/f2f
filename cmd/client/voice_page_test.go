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
	for _, want := range []string{"RTCPeerConnection", "getUserMedia", "voice_title", "download-transcript", "voice_transcript_help", "transcript-enable", "voice_transcript_enable"} {
		if !strings.Contains(body, want) {
			t.Fatalf("page does not contain %q", want)
		}
	}
	for _, want := range []string{"function requestTranscriptLoad", "postJSON('/voice/transcribe-load'", "postJSON('/voice/transcribe-release'", "if (!voiceTranscribe || !transcriptWanted)", "$('transcript-enable').addEventListener('change'"} {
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
	if strings.Contains(body, "__EXTRA_CSS__") {
		t.Fatal("theme placeholder was not replaced")
	}
}

// TestVoicePageAppliesTheSelectedTheme checks that Light, Dark, and a theme
// already retrieved recolor the standalone voice controller the same way as
// the main interface. The page must not follow the operating-system scheme.
func TestVoicePageAppliesTheSelectedTheme(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.UIToken = "tokensecret"
	c.config.TemplateID = "light"
	rec := httptest.NewRecorder()
	c.handleUI(rec, httptest.NewRequest(http.MethodGet, "/voice?token=tokensecret", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("light page: %d", rec.Code)
	}
	light := rec.Body.String()
	if !strings.Contains(light, `<style id="template-css"></style>`) {
		t.Fatal("light voice page should keep an empty theme slot")
	}
	if strings.Contains(light, "prefers-color-scheme") {
		t.Fatal("voice page still follows the operating-system color scheme")
	}
	mark := strings.Index(light, ".topbar img { display: block !important;")
	theme := strings.Index(light, `id="template-css"`)
	if mark < 0 || theme < mark {
		t.Fatal("voice mark rule should stay before the theme stylesheet")
	}

	c.config.TemplateID = "dark"
	rec = httptest.NewRecorder()
	c.handleUI(rec, httptest.NewRequest(http.MethodGet, "/voice?token=tokensecret", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("dark page: %d", rec.Code)
	}
	dark := rec.Body.String()
	if !strings.Contains(dark, "body { background: #1c1e22; color: #e8eaed; }") {
		t.Fatal("dark stylesheet missing from the voice page")
	}
	if !strings.Contains(dark, ".incoming { background: #3a3018 !important;") {
		t.Fatal("dark voice page should keep the incoming-call banner readable")
	}
	if strings.Contains(dark, ".voice-dock .float-panel { background:") {
		t.Fatal("dark voice panels should keep the dark card color")
	}

	id := "aabbccddeeff0011"
	css := "body { background: #123456; color: #eeeeee; }"
	if err := storeCachedTemplate(id, "nuit bleue", css, "10"); err != nil {
		t.Fatal(err)
	}
	c.config.TemplateID = id
	c.config.ServerURL = "http://127.0.0.1:1"
	rec = httptest.NewRecorder()
	c.handleUI(rec, httptest.NewRequest(http.MethodGet, "/voice?token=tokensecret", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("cached theme page: %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "#123456") {
		t.Fatal("cached theme CSS missing from the voice page")
	}
}

// TestVoicePageReloadsWhenTheThemeChanges checks that an open voice page
// picks up a later appearance change, and a client restart, from /state.
func TestVoicePageReloadsWhenTheThemeChanges(t *testing.T) {
	if !strings.Contains(voicePageJS, "seenTemplateStamp !== next.template_stamp") {
		t.Fatal("voice page does not reload when the theme stamp changes")
	}
	if !strings.Contains(voicePageJS, "seenUIInstance !== next.ui_instance") {
		t.Fatal("voice page does not reload after a client restart")
	}
	if !strings.Contains(voicePageJS, "setInterval(watchClient, 2000)") {
		t.Fatal("voice page does not watch the client on the interface refresh rhythm")
	}
	if !strings.Contains(voicePageHTML, `class="action-button action-primary"`) || !strings.Contains(voicePageHTML, `class="secondary action-button action-secondary"`) {
		t.Fatal("voice buttons should use the shared action variants")
	}
}

// TestVoicePageChatUsesExistingThreads checks that the voice chatbox reads and
// sends the same private and room messages as the main interface.
func TestVoicePageChatUsesExistingThreads(t *testing.T) {
	for _, want := range []string{`id="chat-panel"`, `id="chat-form"`, `id="chat-text"`, `data-t="voice_chat"`} {
		if !strings.Contains(voicePageHTML, want) {
			t.Fatalf("voice chat markup missing %q", want)
		}
	}
	if !strings.Contains(voicePageJS, "postJSON('/send', payload)") {
		t.Fatal("voice chat does not send through the existing /send route")
	}
	if !strings.Contains(voicePageJS, "(message.community_id || '') === currentCommunity") {
		t.Fatal("voice private chat does not stay inside the selected community")
	}
	if !strings.Contains(voicePageJS, "appState.chat && appState.chat[currentCommunity]") {
		t.Fatal("voice room chat does not read the community room thread")
	}
	if strings.Contains(voicePageJS, "innerHTML") {
		t.Fatal("voice chat must not inject message HTML")
	}
	if !strings.Contains(voicePageJS, "function avatarNode") || !strings.Contains(voicePageJS, "line.appendChild(avatarNode(message.from, label))") {
		t.Fatal("voice chat does not show the author avatar")
	}
	if !strings.Contains(voicePageJS, "url.indexOf('data:image/') !== 0") {
		t.Fatal("voice chat avatar does not refuse a non-image URL")
	}
	if !strings.Contains(voicePageHTML, ".chat-line .avatar {") || !strings.Contains(voicePageHTML, ".chat-line .chat-pic {") {
		t.Fatal("voice chat avatar styles are missing")
	}
	if !strings.Contains(voicePageJS, "placeholder.value = ''") || !strings.Contains(voicePageJS, "text('voice_peer_pick')") {
		t.Fatal("voice peer selector must start without a chosen interlocutor")
	}
	if !strings.Contains(voicePageJS, "function syncChatComposer") || !strings.Contains(voicePageJS, "$('chat-text').disabled = locked") {
		t.Fatal("voice private chat must stay locked until a peer is chosen")
	}
	if !strings.Contains(voicePageJS, "if (!peer) {") {
		t.Fatal("voice private chat must refuse a send with no interlocutor")
	}
}

// TestVoicePageKeepsTheStageForWindowShare checks that the main area stays
// free for a later window share, with the call controls in the side dock.
func TestVoicePageKeepsTheStageForWindowShare(t *testing.T) {
	stage := strings.Index(voicePageHTML, `id="share-stage"`)
	dock := strings.Index(voicePageHTML, `id="voice-dock"`)
	chat := strings.Index(voicePageHTML, `id="chat-panel"`)
	if stage < 0 || dock < stage || chat < dock {
		t.Fatal("window-share stage should stay before the side dock")
	}
	if !strings.Contains(voicePageHTML, `id="share-videos"`) || !strings.Contains(voicePageHTML, `data-t="voice_share_idle"`) {
		t.Fatal("share stage is missing its reserved video area")
	}
	if !strings.Contains(voicePageHTML, `<section class="share-empty card" id="share-empty">`) || strings.Contains(voicePageHTML, `<div class="share-empty card"`) {
		t.Fatal("the window-share notice should be a section.card so a dark theme can recolor it")
	}
	if !strings.Contains(voicePageJS, "function toggleFold") || !strings.Contains(voicePageHTML, `data-fold="chat-panel"`) {
		t.Fatal("side panels cannot be folded")
	}
	if !strings.Contains(voicePageJS, "voice_unfold") {
		t.Fatal("a folded panel cannot be opened again")
	}
	if strings.Contains(voicePageHTML, "max-width: 960px") {
		t.Fatal("voice page is still limited to the old narrow column")
	}
	if !strings.Contains(voicePageHTML, ".share-stage { min-width: 0; display: flex; flex-direction: column; gap: .75rem; padding: 1rem; background: transparent;") {
		t.Fatal("window-share stage should stay transparent so the theme remains visible")
	}
	for _, id := range []string{"pm-panel", "room-panel", "speaking-panel"} {
		marker := `class="card float-panel collapsed" id="` + id + `"`
		if !strings.Contains(voicePageHTML, marker) {
			t.Fatalf("%s should start collapsed", id)
		}
	}
	count := strings.Index(voicePageHTML, `id="room-count"`)
	body := strings.Index(voicePageHTML, `id="speaking-panel"`)
	foldBody := strings.Index(voicePageHTML[body:], `class="float-body"`)
	if count < 0 || body < 0 || foldBody < 0 || count < body || count > body+foldBody {
		t.Fatal("participant count should stay visible in the collapsed participants header")
	}
	toggle := strings.Index(voicePageHTML, `id="dock-toggle"`)
	if toggle < 0 || toggle > dock {
		t.Fatal("the right column toggle should stay outside that column")
	}
	if !strings.Contains(voicePageHTML, ".voice-shell.dock-hidden .voice-dock > :not(#chat-panel) { display: none; }") {
		t.Fatal("hiding the right column should leave the discussion card visible")
	}
	if !strings.Contains(voicePageHTML, ".voice-shell.dock-hidden #chat-log { flex: 1; max-height: none; min-height: 8rem; }") {
		t.Fatal("hidden side panels should let the discussion fill the column height")
	}
	if strings.Contains(voicePageHTML, ".voice-shell.dock-hidden .voice-dock { display: none; }") {
		t.Fatal("hiding the right column still hides the discussion card")
	}
	if !strings.Contains(voicePageHTML, ".float-head h2, .float-head h3 { margin: 0; min-width: 0; font-size: 1rem;") {
		t.Fatal("panel titles should stay smaller than the page heading")
	}
	if !strings.Contains(voicePageJS, "function toggleDock") || !strings.Contains(voicePageJS, "voice_show_dock") {
		t.Fatal("the right column cannot be shown again after it is hidden")
	}
	if strings.Contains(voicePageHTML, ".voice-dock .float-panel { background:") {
		t.Fatal("side panels must keep the appearance card color")
	}
	if !strings.Contains(voicePageJS, "function softenDockPanels") || !strings.Contains(voicePageJS, "const alpha = 0.75;") || !strings.Contains(voicePageJS, `.voice-dock .float-panel, #share-empty`) {
		t.Fatal("side panels and the window-share notice should keep the theme color with a little transparency")
	}
}

// TestVoiceHelpSitsOnACard checks that the microphone notice stays on the
// same card surface that themes already recolor, instead of the page photo.
func TestVoiceHelpSitsOnACard(t *testing.T) {
	start := strings.Index(voicePageHTML, `id="voice-intro"`)
	help := strings.Index(voicePageHTML, `data-t="voice_help"`)
	status := strings.Index(voicePageHTML, `id="status"`)
	if start < 0 || help < start || status < help {
		t.Fatal("microphone help and status should sit in the intro card")
	}
	card := strings.LastIndex(voicePageHTML[:help], `<section class="card float-panel"`)
	if card < 0 || card > help {
		t.Fatal("microphone help is outside the themed card")
	}
	if !strings.Contains(voicePageHTML, ".meta, .muted, .help, .link { color: inherit; }") {
		t.Fatal("voice help should follow the theme text color")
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

// TestVoicePageKeepsSpeakingAndICELocal checks that the controller ignores
// network speaking messages and bounds pending ICE candidates.
func TestVoicePageKeepsSpeakingAndICELocal(t *testing.T) {
	if !strings.Contains(voicePageJS, "const pendingIceCap = 32;") {
		t.Fatal("pending ICE candidates are not capped")
	}
	if strings.Contains(voicePageJS, "call.speaking = !!(msg.payload && msg.payload.speaking)") {
		t.Fatal("network speaking messages still drive the local indicator")
	}
	if strings.Contains(voicePageJS, "$('room-panel').hidden = metadata === 'client'") {
		t.Fatal("client metadata mode still hides the room panel")
	}
	if !strings.Contains(voicePageJS, "incoming-banner") || !strings.Contains(voicePageJS, "voice_you") {
		t.Fatal("voice page does not surface an incoming call or the local participant")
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
	if !strings.Contains(homePage, `<a class="action-button action-secondary" id="voice-link"`) {
		t.Fatal("voice link must use the same topbar button format")
	}
	if strings.Contains(homePage, `.topbar-voice { display: contents; }`) {
		t.Fatal("voice zone must stay separate from Documentation")
	}
	if !strings.Contains(homePage, `.topbar-voice { margin-right: .75rem; }`) {
		t.Fatal("voice zone must keep a gap before the user zone")
	}
}
