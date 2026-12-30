package main

import (
	"strings"
	"testing"
)

// TestValidateVoiceICEURLForms checks accepted WebRTC forms and rejects URL
// components that could change the endpoint or its query semantics.
func TestValidateVoiceICEURLForms(t *testing.T) {
	valid := []string{
		"stun:stun.example.org",
		"stun://stun.example.org:3478",
		"stun:[::1]:3478",
		"turn:turn.example.org:3478?transport=udp",
		"turns://turn.example.org:443?transport=tcp",
	}
	for _, raw := range valid {
		if err := validateVoiceICEURL(raw); err != nil {
			t.Errorf("valid URL %q rejected: %v", raw, err)
		}
	}
	invalid := []string{
		"https://stun.example.org",
		"stun:stun.example.org/path",
		"stun://stun.example.org/",
		"stun://stun.example.org?transport=udp",
		"stun://stun.example.org?",
		"stun://user@stun.example.org",
		"stun://stun.example.org:0",
		"stun://stun.example.org:65536",
		"stun://stun.example.org:bad",
		"turn://turn.example.org?transport=udp&transport=tcp",
		"turn://turn.example.org?transport=",
		"turn://turn.example.org?transport=invalid",
		"turn://turn.example.org?other=value",
		"turn://turn.example.org#fragment",
	}
	for _, raw := range invalid {
		if err := validateVoiceICEURL(raw); err == nil {
			t.Errorf("invalid URL %q accepted", raw)
		}
	}
}

// TestValidateVoiceICEServersBounds checks aggregate limits and credential
// control-character rejection.
func TestValidateVoiceICEServersBounds(t *testing.T) {
	if err := validateVoiceICEServers(make([]VoiceICEServer, maxVoiceICEServers+1)); err == nil {
		t.Fatal("too many ICE servers accepted")
	}
	servers := []VoiceICEServer{
		{URLs: []string{"stun:one.example.org", "stun:two.example.org"}},
		{URLs: []string{"turn:three.example.org"}},
	}
	if err := validateVoiceICEServers(servers); err != nil {
		t.Fatalf("valid server list rejected: %v", err)
	}
	servers[0].Username = "bad\tuser"
	if err := validateVoiceICEServers(servers); err == nil {
		t.Fatal("credential control character accepted")
	}
	servers[0].Username = "user"
	servers[0].URLs = []string{strings.Repeat("a", 513)}
	if err := validateVoiceICEServers(servers); err == nil {
		t.Fatal("oversized ICE URL accepted")
	}
}
