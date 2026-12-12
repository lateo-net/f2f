package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestTermsHashOmitsTheBody checks that /v1/info carries only the hash and
// that /v1/terms returns the text. A too-long paste is dropped.
func TestTermsHashOmitsTheBody(t *testing.T) {
	text, hash, tooLong := prepareTerms("  Bonjour\r\nle monde  ")
	if tooLong || text != "Bonjour\nle monde" || len(hash) != 64 {
		t.Fatalf("normalized: %q %q tooLong=%v", text, hash, tooLong)
	}
	s := &Server{terms: text, termsHash: hash}
	rec := httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	if !strings.Contains(rec.Body.String(), `"terms_sha256":"`+hash+`"`) || strings.Contains(rec.Body.String(), "Bonjour") {
		t.Fatalf("info leaked the text: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleTerms(rec, httptest.NewRequest(http.MethodGet, "/v1/terms", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Bonjour") {
		t.Fatalf("terms: %d %s", rec.Code, rec.Body.String())
	}

	long := strings.Repeat("é", maxTermsRunes+1)
	if utf8.RuneCountInString(long) != maxTermsRunes+1 {
		t.Fatal("rune count")
	}
	text, hash, tooLong = prepareTerms(long)
	if !tooLong || text != "" || hash != "" {
		t.Fatalf("over cap: %q %q tooLong=%v", text, hash, tooLong)
	}
	text, hash, tooLong = prepareTerms(" \n ")
	if tooLong || text != "" || hash != "" {
		t.Fatalf("blank: %q %q", text, hash)
	}
}

// TestDefaultTermsWhenTheKeyIsAbsent checks that a missing terms key keeps the
// short built-in text, and that an explicit empty string turns the terms off.
func TestDefaultTermsWhenTheKeyIsAbsent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.json")
	if err := os.WriteFile(path, []byte(`{"listen":":9"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadConfig(path).Terms; got != defaultTerms {
		t.Fatalf("omitted: %q", got)
	}
	if err := os.WriteFile(path, []byte(`{"terms":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadConfig(path).Terms; got != "" {
		t.Fatalf("empty should disable terms: %q", got)
	}
	example, err := os.ReadFile(filepath.Join("..", "..", "examples", "f2f-server.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := json.Unmarshal(example, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Terms != defaultTerms {
		t.Fatalf("example terms differ:\n%q", cfg.Terms)
	}
}
