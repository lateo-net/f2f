//go:build linux

package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"f2f/internal/blocklist"
)

// TestForwardedClientIPRequiresTheLocalToken checks that the visitor address
// is taken from the wrapper only on a local connection that presents the token.
// A remote client cannot choose the address, and a local connection without
// the token is rejected instead of inheriting the loopback identity.
func TestForwardedClientIPRequiresTheLocalToken(t *testing.T) {
	s := &Server{bl: blocklist.EmbeddedBogons(true)}
	seen := ""
	h := guardRequests(s, "secret-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = clientIP(r)
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-F2F-Proxy-Token", "secret-token")
	req.Header.Set("X-F2F-Client-IP", "8.8.8.8")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || seen != "8.8.8.8" {
		t.Fatalf("forwarded: code=%d ip=%q body=%s", rec.Code, seen, rec.Body.String())
	}
	if rec.Header().Get("X-F2F-Proxy") != "accepted" {
		t.Fatalf("health header: %q", rec.Header().Get("X-F2F-Proxy"))
	}

	seen = ""
	req = httptest.NewRequest(http.MethodGet, "/v1/info", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-F2F-Proxy-Token", "secret-token")
	req.Header.Set("X-F2F-Client-IP", "8.8.8.8")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || seen != "8.8.8.8" {
		t.Fatalf("info: code=%d ip=%q", rec.Code, seen)
	}
	if rec.Header().Get("X-F2F-Proxy") != "" {
		t.Fatalf("proxy header leaked outside /health: %q", rec.Header().Get("X-F2F-Proxy"))
	}

	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "[::1]:9"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || rec.Header().Get("X-F2F-Proxy") != "" {
		t.Fatalf("bare loopback: %d %q", rec.Code, rec.Header().Get("X-F2F-Proxy"))
	}

	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "127.0.0.1:9"
	req.Header.Set("X-F2F-Proxy-Token", "nope")
	req.Header.Set("X-F2F-Client-IP", "8.8.8.8")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || rec.Header().Get("X-F2F-Proxy") != "" {
		t.Fatalf("wrong token: %d %q", rec.Code, rec.Header().Get("X-F2F-Proxy"))
	}

	seen = ""
	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "8.8.8.8:9"
	req.Header.Set("X-F2F-Proxy-Token", "secret-token")
	req.Header.Set("X-F2F-Client-IP", "1.1.1.1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || seen != "8.8.8.8" {
		t.Fatalf("spoof from the internet: code=%d ip=%q", rec.Code, seen)
	}

	seen = ""
	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = ""
	req.Header.Set("X-F2F-Proxy-Token", "secret-token")
	req.Header.Set("X-F2F-Client-IP", "::ffff:1.1.1.1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || seen != "1.1.1.1" {
		t.Fatalf("unix peer: code=%d ip=%q", rec.Code, seen)
	}

	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "127.0.0.1:9"
	req.Header.Set("X-F2F-Proxy-Token", "secret-token")
	req.Header.Set("X-F2F-Client-IP", "127.0.0.1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || rec.Header().Get("X-F2F-Proxy") != "accepted" {
		t.Fatalf("blocked visitor through the wrapper: %d %q", rec.Code, rec.Header().Get("X-F2F-Proxy"))
	}

	// Without a token the header is ignored and loopback stays a bogon.
	// ::1 is not in that list, so a direct v6 loopback client still reaches the handler.
	plain := guardRequests(s, "", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = clientIP(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	seen = ""
	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "8.8.8.8:9"
	req.Header.Set("X-F2F-Client-IP", "1.1.1.1")
	rec = httptest.NewRecorder()
	plain.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || seen != "8.8.8.8" || rec.Header().Get("X-F2F-Proxy") != "" {
		t.Fatalf("token disabled: code=%d ip=%q header=%q", rec.Code, seen, rec.Header().Get("X-F2F-Proxy"))
	}
	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "127.0.0.1:9"
	rec = httptest.NewRecorder()
	plain.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("loopback without a token: %d", rec.Code)
	}
}

// TestAllowLoopbackKeepsProxyAuthentication checks that the local test exception
// allows a direct loopback client without trusting forwarded addresses or
// bypassing proxy authentication.
func TestAllowLoopbackKeepsProxyAuthentication(t *testing.T) {
	s := &Server{}
	s.reloadBlocklists("", nil, false, true, true)
	seen := ""
	direct := guardRequests(s, "", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = clientIP(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-F2F-Client-IP", "8.8.8.8")
	rec := httptest.NewRecorder()
	direct.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || seen != "127.0.0.1" {
		t.Fatalf("direct loopback: code=%d ip=%q body=%s", rec.Code, seen, rec.Body.String())
	}

	proxied := guardRequests(s, "secret-token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	rec = httptest.NewRecorder()
	proxied.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("proxy authentication was bypassed: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

// TestProxyTokenIsNotLogged checks that enabling the wrapper records the
// mode and never the token itself.
func TestProxyTokenIsNotLogged(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	cfg := Config{
		Listen:       "unix:/tmp/f2f.sock",
		DB:           "f2f.db",
		ProxyToken:   "super-secret-token",
		AllowCreate:  true,
		AllowPrivate: true,
	}
	logStartupConfig(cfg, "off", 32, nil, false)
	got := buf.String()
	if strings.Contains(got, "super-secret-token") {
		t.Fatalf("token leaked: %q", got)
	}
	if !strings.Contains(got, "[config] forwarded client IP on for the local reverse proxy") {
		t.Fatalf("missing proxy line: %q", got)
	}
	if !strings.Contains(got, "[config] peer events immediate") {
		t.Fatalf("missing peer-event line: %q", got)
	}
}

// TestExpandConfigPathsAndLocalListen checks $HOME expansion and which
// listen values may be paired with a proxy token.
func TestExpandConfigPathsAndLocalListen(t *testing.T) {
	t.Setenv("HOME", "/srv/acct")
	cfg := Config{
		Listen:    "unix:$HOME/f2f/f2f.sock",
		DB:        "$HOME/f2f/f2f.db",
		Blocklist: "~/f2f/blocklist.txt",
	}
	expandConfigPaths(&cfg)
	if cfg.Listen != "unix:/srv/acct/f2f/f2f.sock" || cfg.DB != "/srv/acct/f2f/f2f.db" {
		t.Fatalf("expanded: listen=%q db=%q", cfg.Listen, cfg.DB)
	}
	if cfg.Blocklist != "/srv/acct/f2f/blocklist.txt" {
		t.Fatalf("tilde: %q", cfg.Blocklist)
	}
	if !listenIsLocalOnly(cfg.Listen) || !listenIsLocalOnly("127.0.0.1:8080") || !listenIsLocalOnly("[::1]:8080") {
		t.Fatal("local addresses were rejected")
	}
	for _, addr := range []string{":8080", "0.0.0.0:8080", "192.168.1.2:8080", "unix:"} {
		if listenIsLocalOnly(addr) {
			t.Fatalf("should not be local-only: %s", addr)
		}
	}

	example, err := os.ReadFile(filepath.Join("..", "..", "examples", "shared-hosting", "f2f-hosted-server.json"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(path, example, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := loadConfig(path)
	if loaded.Listen != "unix:/srv/acct/f2f/f2f.sock" || loaded.DB != "/srv/acct/f2f/f2f.db" {
		t.Fatalf("hosted example: listen=%q db=%q", loaded.Listen, loaded.DB)
	}
	if strings.TrimSpace(loaded.ProxyToken) != "" {
		t.Fatal("the example must not contain a proxy token")
	}
	if !listenIsLocalOnly(loaded.Listen) {
		t.Fatal("hosted example is not local-only")
	}
}

// TestSQLitePathNoteNamesADirectory checks the hint printed when SQLite
// refuses the database with error 14.
func TestSQLitePathNoteNamesADirectory(t *testing.T) {
	dir := t.TempDir()
	if note := sqlitePathNote(dir); note != " (path is a directory)" {
		t.Fatalf("directory note %q", note)
	}
	db := filepath.Join(dir, "f2f.db")
	if err := os.WriteFile(db, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(db, 0o000); err != nil {
		t.Fatal(err)
	}
	if note := sqlitePathNote(db); note != " (database file is not readable and writable)" {
		t.Fatalf("mode note %q", note)
	}
}
