package main

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestDefaultAvatarAndSafeData(t *testing.T) {
	got := defaultAvatar()
	if safeAvatarData(got) != got {
		t.Fatal("bot avatar was rejected")
	}
	if !strings.HasPrefix(got, "data:image/svg+xml;base64,") || strings.Contains(got, "fontawesome.com") {
		t.Fatal("bot avatar should be an embedded picture and no remote address")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(got, "data:image/svg+xml;base64,"))
	if err != nil || !strings.Contains(string(raw), `d="M320`) || !strings.Contains(string(raw), `fill="#fff"`) {
		t.Fatalf("robot shape missing: %v %q", err, raw)
	}
	if safeAvatarData("data:image/jpeg;base64,aaaa") == "" {
		t.Fatal("jpeg data url was rejected")
	}
	if safeAvatarData(`data:image/svg+xml,<svg onload="x">`) != "" {
		t.Fatal("markup in the data url was accepted")
	}
	if safeAvatarData("https://example.test/a.png") != "" {
		t.Fatal("remote url was accepted")
	}
}
