package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestProfileDescriptionValidation checks trimming, control-character rejection,
// and the shared description length limit.
func TestProfileDescriptionValidation(t *testing.T) {
	if got, ok := cleanProfileDescription("  Bonjour\r\n"); !ok || got != "Bonjour" {
		t.Fatalf("clean description = %q, %v", got, ok)
	}
	if _, ok := cleanProfileDescription("interdit\x00"); ok {
		t.Fatal("control character was accepted")
	}
	if _, ok := cleanProfileDescription(strings.Repeat("a", maxProfileDescriptionRunes+1)); ok {
		t.Fatal("oversized description was accepted")
	}
}

// TestProfileDescriptionStorageAndCompatibility checks persistence, older
// payload compatibility, UI exposure, and explicit clearing.
func TestProfileDescriptionStorageAndCompatibility(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const (
		peer      = "abcdabcdabcdabcd"
		community = "community"
	)
	c.mu.Lock()
	changed := c.storeProfileLocked(peer, community, "Ada", "", "Bonjour", true, true)
	c.mu.Unlock()
	if !changed || c.profiles[community][peer].Description != "Bonjour" {
		t.Fatalf("description was not stored: %+v", c.profiles[community][peer])
	}

	// An older payload without description must preserve the existing value.
	c.mu.Lock()
	c.storeProfileLocked(peer, community, "Ada", "", "", true, false)
	c.mu.Unlock()
	if got := c.profiles[community][peer].Description; got != "Bonjour" {
		t.Fatalf("description was lost: %q", got)
	}
	if got := c.profilesForUI()[community][peer]["description"]; got != "Bonjour" {
		t.Fatalf("description missing from UI profile: %q", got)
	}

	// An explicit empty description clears it.
	c.mu.Lock()
	c.storeProfileLocked(peer, community, "Ada", "", "", true, true)
	c.mu.Unlock()
	if got := c.profiles[community][peer].Description; got != "" {
		t.Fatalf("description was not cleared: %q", got)
	}
}

// TestProfilePayloadIncludesDescription checks that the local description is
// included in the signed PROFILE payload.
func TestProfilePayloadIncludesDescription(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Description = "Bonjour"
	frame, _, err := c.profilePayload()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(frame), "PROFILE ") {
		t.Fatalf("invalid profile frame: %q", frame)
	}
	var body map[string]any
	if err := json.Unmarshal(frame[len("PROFILE "):], &body); err != nil {
		t.Fatal(err)
	}
	if body["description"] != "Bonjour" {
		t.Fatalf("payload description = %+v", body)
	}
}

// TestHandleDescriptionSavesAndRejectsInvalidInput checks persistence through
// the local UI handler and rejection of invalid descriptions.
func TestHandleDescriptionSavesAndRejectsInvalidInput(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/description", strings.NewReader(`{"description":"Bonjour"}`))
	rec := httptest.NewRecorder()
	c.handleDescription(rec, req)
	if rec.Code != http.StatusNoContent || c.config.Description != "Bonjour" {
		t.Fatalf("description save: %d %+v", rec.Code, c.config.Description)
	}

	req = httptest.NewRequest(http.MethodPost, "/description", strings.NewReader(`{"description":"interdit\u0000"}`))
	rec = httptest.NewRecorder()
	c.handleDescription(rec, req)
	if rec.Code != http.StatusBadRequest || c.config.Description != "Bonjour" {
		t.Fatalf("invalid description changed config: %d %q", rec.Code, c.config.Description)
	}
}
