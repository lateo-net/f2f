package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
)

// TestFilterWordsDefaultsOn checks that a missing key stays on and an explicit false turns the lists off.
func TestFilterWordsDefaultsOn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.json")
	if err := os.WriteFile(path, []byte(`{"listen":":9"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !loadConfig(path).FilterWords {
		t.Fatal("omitted key should stay on")
	}
	if err := os.WriteFile(path, []byte(`{"filter_words":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if loadConfig(path).FilterWords {
		t.Fatal("explicit false should disable")
	}
	s := &Server{filterWords: true}
	rec := httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	if !strings.Contains(rec.Body.String(), `"filter_words":true`) {
		t.Fatalf("info: %s", rec.Body.String())
	}
}

// TestWordFilterOverride checks that the moderator's on or off wins over the server, and a member cannot write it.
func TestWordFilterOverride(t *testing.T) {
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mod, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	member, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "abcdef0123456789abcdef0123456789"
	if err := st.SetCreator(cid, mod.ID); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		store:       st,
		communities: map[string]*Community{},
		lockouts:    map[string]*lockout{},
		peerScore:   map[string]int{},
		filterWords: true,
	}
	view := getWordFilter(t, s, cid, member)
	if !view.Enabled || view.Override != "" {
		t.Fatalf("default: %+v", view)
	}
	if rec := postWordFilter(s, cid, member, false); rec.Code != http.StatusForbidden {
		t.Fatalf("member: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postWordFilter(s, cid, mod, false); rec.Code != http.StatusNoContent {
		t.Fatalf("off: %d %s", rec.Code, rec.Body.String())
	}
	view = getWordFilter(t, s, cid, member)
	if view.Enabled || view.Override != "off" {
		t.Fatalf("moderator off: %+v", view)
	}
	s.filterWords = false
	if rec := postWordFilter(s, cid, mod, true); rec.Code != http.StatusNoContent {
		t.Fatalf("on: %d %s", rec.Code, rec.Body.String())
	}
	view = getWordFilter(t, s, cid, member)
	if !view.Enabled || view.Override != "on" {
		t.Fatalf("moderator on against server: %+v", view)
	}
	if strings.Contains(view.Override, "connard") {
		t.Fatal("text leaked")
	}
}

type wordFilterView struct {
	Enabled  bool   `json:"enabled"`
	Override string `json:"override"`
}

// postWordFilter signs wordfilter|on or wordfilter|off.
func postWordFilter(s *Server, cid string, id *protocol.PeerIdentity, enabled bool) *httptest.ResponseRecorder {
	mode := "off"
	if enabled {
		mode = "on"
	}
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte("wordfilter|"+mode))
	body, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      id.ID,
		"enabled":      enabled,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	rec := httptest.NewRecorder()
	s.handleWordFilter(rec, httptest.NewRequest(http.MethodPost, "/v1/community/word-filter", bytes.NewReader(body)))
	return rec
}

// getWordFilter reads the flag as a signed member.
func getWordFilter(t *testing.T, s *Server, cid string, id *protocol.PeerIdentity) wordFilterView {
	t.Helper()
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte("wordfilter-read"))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	rec := httptest.NewRecorder()
	s.handleWordFilter(rec, httptest.NewRequest(http.MethodGet, "/v1/community/word-filter?"+q.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("read: %d %s", rec.Code, rec.Body.String())
	}
	var view wordFilterView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}
