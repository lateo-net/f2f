package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"f2f/internal/bot"
	"f2f/internal/protocol"
	"f2f/internal/storage"
)

// TestCommunityModPrompt checks that only the moderator can store a policy,
// that the signature covers the prompt, and that the prompt stays out of the log.
func TestCommunityModPrompt(t *testing.T) {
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
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	secret := "interdit : harcèlement\nautorise : entraide"
	if rec := postMod(s, cid, member, "warn", secret); rec.Code != http.StatusForbidden {
		t.Fatalf("member: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postMod(s, cid, mod, "nope", secret); rec.Code != http.StatusBadRequest {
		t.Fatalf("level: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postMod(s, cid, mod, "warn", strings.Repeat("a", maxModPromptRunes+1)); rec.Code != http.StatusBadRequest {
		t.Fatalf("long prompt: %d", rec.Code)
	}
	tampered := signedMod(cid, mod, "warn", secret)
	tampered.Prompt = "autre règle"
	if rec := sendMod(s, tampered); rec.Code != http.StatusUnauthorized {
		t.Fatalf("swapped prompt: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postMod(s, cid, mod, "warn", secret); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "ollama not configured") {
		t.Fatalf("without endpoint: %d %s", rec.Code, rec.Body.String())
	}
	s.ollama = bot.New("http://127.0.0.1:9", "m")
	if rec := postMod(s, cid, mod, "warn", secret); rec.Code != http.StatusNoContent {
		t.Fatalf("set: %d %s", rec.Code, rec.Body.String())
	}
	level, prompt := getMod(t, s, cid, mod)
	if level != "warn" || prompt != secret {
		t.Fatalf("got %q %q", level, prompt)
	}
	if rec := getModRaw(s, cid, member); rec.Code != http.StatusForbidden {
		t.Fatalf("member read: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postMod(s, cid, mod, "off", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body.String())
	}
	level, prompt = getMod(t, s, cid, mod)
	if level != "off" || prompt != "" {
		t.Fatalf("cleared %q %q", level, prompt)
	}
	if err := st.Ban(cid, mod.ID); err != nil {
		t.Fatal(err)
	}
	if rec := postMod(s, cid, mod, "ban", "x"); rec.Code != http.StatusForbidden {
		t.Fatalf("banned: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(buf.String(), "harcèlement") || strings.Contains(buf.String(), secret) {
		t.Fatalf("prompt leaked: %s", buf.String())
	}
}

// TestServerInfoOllamaFlag checks that /v1/info says whether an endpoint is set, without its address.
func TestServerInfoOllamaFlag(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	if !strings.Contains(rec.Body.String(), `"ollama":false`) {
		t.Fatalf("info: %s", rec.Body.String())
	}
	s.ollama = bot.New("http://127.0.0.1:9", "m")
	rec = httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	if !strings.Contains(rec.Body.String(), `"ollama":true`) || !strings.Contains(rec.Body.String(), `"ollama_up":false`) || strings.Contains(rec.Body.String(), "127.0.0.1") {
		t.Fatalf("configured but silent: %s", rec.Body.String())
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "m"}}})
	}))
	defer up.Close()
	s.ollama = bot.New(up.URL, "m")
	if !s.ollama.Healthy() {
		t.Fatal("probe")
	}
	rec = httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	if !strings.Contains(rec.Body.String(), `"ollama_up":true`) || strings.Contains(rec.Body.String(), "127.0.0.1") {
		t.Fatalf("answering: %s", rec.Body.String())
	}
}

type modBody struct {
	CommunityID string `json:"community_id"`
	PeerID      string `json:"peer_id"`
	Level       string `json:"level"`
	Prompt      string `json:"prompt"`
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
	PublicKey   string `json:"public_key"`
}

func signedMod(cid string, id *protocol.PeerIdentity, level, prompt string) modBody {
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte(modSignPayload(level, prompt)))
	return modBody{
		CommunityID: cid,
		PeerID:      id.ID,
		Level:       level,
		Prompt:      prompt,
		Timestamp:   ts,
		Signature:   base64.StdEncoding.EncodeToString(sig),
		PublicKey:   base64.StdEncoding.EncodeToString(id.PublicKey),
	}
}

func postMod(s *Server, cid string, id *protocol.PeerIdentity, level, prompt string) *httptest.ResponseRecorder {
	return sendMod(s, signedMod(cid, id, level, prompt))
}

func sendMod(s *Server, body modBody) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/v1/community/mod", bytes.NewReader(b))
	req.RemoteAddr = "192.0.2.4:9"
	rec := httptest.NewRecorder()
	s.handleSetCommunityMod(rec, req)
	return rec
}

func getMod(t *testing.T, s *Server, cid string, id *protocol.PeerIdentity) (string, string) {
	t.Helper()
	rec := getModRaw(s, cid, id)
	if rec.Code != http.StatusOK {
		t.Fatalf("read: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Level  string `json:"level"`
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Level, out.Prompt
}

func getModRaw(s *Server, cid string, id *protocol.PeerIdentity) *httptest.ResponseRecorder {
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte("mod-read"))
	q := url.Values{}
	q.Set("community_id", cid)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	req := httptest.NewRequest(http.MethodGet, "/v1/community/mod?"+q.Encode(), nil)
	req.RemoteAddr = "192.0.2.4:9"
	rec := httptest.NewRecorder()
	s.handleSetCommunityMod(rec, req)
	io.Copy(io.Discard, rec.Result().Body)
	return rec
}
