package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"f2f/internal/protocol"
)

// TestVoiceMetadataFallback checks old-server and invalid-server behavior.
func TestVoiceMetadataFallback(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		mode string
		want string
	}{
		{mode: "", want: protocol.VoiceMetadataHybrid},
		{mode: protocol.VoiceMetadataServer, want: protocol.VoiceMetadataServer},
		{mode: "unknown", want: protocol.VoiceMetadataClient},
	} {
		c.setVoiceMetadata(test.mode)
		got, _ := c.voiceConfigSnapshot()
		if got != test.want {
			t.Fatalf("mode %q produced %q, want %q", test.mode, got, test.want)
		}
	}
}

// TestVoiceConfigIsAuthenticatedAndCopied checks that the local route does not
// expose ICE configuration without the UI token and cannot mutate client state.
func TestVoiceConfigIsAuthenticatedAndCopied(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.UIToken = "tokensecret"
	c.config.VoiceICEServers = []VoiceICEServer{{
		URLs:       []string{"stun:stun.example.org:3478"},
		Username:   "browser-user",
		Credential: "browser-credential",
	}}

	rec := httptest.NewRecorder()
	c.handleUI(rec, httptest.NewRequest(http.MethodGet, "/voice/config", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: %d, want 401", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/voice/config?token=tokensecret", nil)
	rec = httptest.NewRecorder()
	c.handleUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated config: %d %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Metadata   string           `json:"voice_room_metadata"`
		Servers    []VoiceICEServer `json:"voice_ice_servers"`
		Transcribe bool             `json:"voice_transcribe"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Metadata != protocol.VoiceMetadataHybrid || len(response.Servers) != 1 {
		t.Fatalf("unexpected response: %+v", response)
	}

	_, servers := c.voiceConfigSnapshot()
	servers[0].URLs[0] = "stun:changed.example.org"
	_, again := c.voiceConfigSnapshot()
	if again[0].URLs[0] != "stun:stun.example.org:3478" {
		t.Fatal("snapshot aliases the stored ICE URL slice")
	}
}

// TestVoiceConfigRejectsNonGET checks the route method boundary.
func TestVoiceConfigRejectsNonGET(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.UIToken = "tokensecret"
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/voice/config?token=tokensecret", nil)
	c.handleUI(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec.Code)
	}
}
