package main

import (
	"os"
	"path/filepath"
	"testing"

	"f2f/internal/protocol"
)

// TestVoiceMetadataModeFailClosed checks normalized and invalid roster modes.
func TestVoiceMetadataModeFailClosed(t *testing.T) {
	for _, test := range []struct {
		mode string
		want string
	}{
		{mode: "", want: protocol.VoiceMetadataHybrid},
		{mode: protocol.VoiceMetadataClient, want: protocol.VoiceMetadataClient},
		{mode: protocol.VoiceMetadataHybrid, want: protocol.VoiceMetadataHybrid},
		{mode: protocol.VoiceMetadataServer, want: protocol.VoiceMetadataServer},
		{mode: "invalid", want: protocol.VoiceMetadataClient},
	} {
		s := &Server{voiceRoomMetadata: test.mode}
		if got := s.voiceMetadataMode(); got != test.want {
			t.Errorf("mode %q produced %q, want %q", test.mode, got, test.want)
		}
	}
}

// TestLoadConfigVoiceMetadataFallback checks safe defaults for an invalid
// hand-edited server configuration.
func TestLoadConfigVoiceMetadataFallback(t *testing.T) {
	if got := loadConfig("").VoiceRoomMetadata; got != protocol.VoiceMetadataHybrid {
		t.Fatalf("default mode = %q", got)
	}
	path := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(path, []byte(`{"voice_room_metadata":"invalid"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := loadConfig(path).VoiceRoomMetadata; got != protocol.VoiceMetadataClient {
		t.Fatalf("invalid mode = %q, want client", got)
	}
}
