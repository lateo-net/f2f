//go:build linux

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestFileSharingSwitchRefusesIndexes checks that allow_files false closes
// both index routes before a blob is stored or returned.
func TestFileSharingSwitchRefusesIndexes(t *testing.T) {
	s := &Server{filesDisabled: true}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := httptest.NewRecorder()
		s.handleIndex(rec, httptest.NewRequest(method, "/v1/index", nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s /v1/index: %d %s", method, rec.Code, rec.Body.String())
		}
	}
}

// TestPublicInfoPublishesTheFileSwitch checks that members can read whether
// file search and sharing are allowed. The zero-value server keeps them on.
func TestPublicInfoPublishesTheFileSwitch(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["files"] != true {
		t.Fatalf("default files flag: %v", body["files"])
	}
	s.filesDisabled = true
	rec = httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["files"] != false {
		t.Fatalf("disabled files flag: %v", body["files"])
	}
}
