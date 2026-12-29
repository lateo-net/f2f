//go:build linux

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"f2f/internal/update"
)

func TestPrepareClientUpdatesDefaults(t *testing.T) {
	inet := prepareClientUpdates(&Config{})
	if !inet.Enabled || inet.Forge != update.ForgeGitHub || inet.URL != update.DefaultGitHubURL {
		t.Fatalf("internet: %+v", inet)
	}
	lan := prepareClientUpdates(&Config{AllowPrivate: true})
	if lan.Forge != update.ForgeForgejo || lan.URL != "" || !lan.Enabled {
		t.Fatalf("lan: %+v", lan)
	}
}

func TestPrepareClientUpdatesEnvImposesCheck(t *testing.T) {
	t.Setenv("F2F_CLIENT_UPDATE_AUTO_CHECK", "false")
	p := prepareClientUpdates(&Config{})
	if p.AutoCheck == nil || *p.AutoCheck {
		t.Fatalf("auto check: %+v", p)
	}
}

func TestPrepareServerUpdatesInvalidDisables(t *testing.T) {
	p := prepareServerUpdates(&Config{ServerUpdates: &update.Config{Source: "other"}})
	if p.Enabled || p.URL != "" {
		t.Fatalf("invalid stayed active: %+v", p)
	}
}

func TestServerInfoPublishesClientUpdates(t *testing.T) {
	s := &Server{clientUpdates: update.DefaultPolicy(false)}
	rec := httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var info struct {
		Updates update.Policy `json:"client_updates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Updates.URL != update.DefaultGitHubURL || info.Updates.Channel != "" {
		t.Fatalf("published %+v", info.Updates)
	}
}
