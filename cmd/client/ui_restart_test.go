package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestUIInstanceIDChangesAcrossClients checks that a new client process gets a
// fresh UI instance instead of reusing the persistent peer identity.
func TestUIInstanceIDChangesAcrossClients(t *testing.T) {
	first, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if first.uiInstanceID == "" || second.uiInstanceID == "" {
		t.Fatal("UI instance ID was not generated")
	}
	if first.uiInstanceID == second.uiInstanceID {
		t.Fatal("two client processes share a UI instance ID")
	}
}

// TestStateExposesUIInstanceAndRestartStamp checks the browser-facing fields
// used to detect a restart, including compatibility with the old stamp reload.
func TestStateExposesUIInstanceAndRestartStamp(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.uiInstanceID = "instance-a"
	c.templateStamp = "light:abc"
	c.config.UIToken = "tokensecret"
	req := httptest.NewRequest(http.MethodGet, "/state", nil)
	req.Header.Set("X-F2F-Token", "tokensecret")
	rec := httptest.NewRecorder()
	c.handleUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /state: %d %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Instance string `json:"ui_instance"`
		Stamp    string `json:"template_stamp"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Instance != "instance-a" {
		t.Fatalf("ui_instance = %q", payload.Instance)
	}
	if payload.Stamp != "light:abc:instance-a" {
		t.Fatalf("template_stamp = %q", payload.Stamp)
	}
}

// TestUIReloadDetectsClientRestart checks the page-side guard which reloads
// only after a previously seen UI instance has changed.
func TestUIReloadDetectsClientRestart(t *testing.T) {
	for _, needle := range []string{
		`var seenUIInstance = '';`,
		`if (next.ui_instance)`,
		`if (seenUIInstance && seenUIInstance !== next.ui_instance)`,
		`location.reload();`,
		`seenUIInstance = next.ui_instance;`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing UI restart fragment %q", needle)
		}
	}
}

// TestRenderHomeDisablesCaching checks that a forced reload cannot reuse an
// HTML page embedded by an earlier client process.
func TestRenderHomeDisablesCaching(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	c.renderHome(rec)
	if rec.Code != http.StatusOK {
		t.Fatalf("renderHome: %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
}
