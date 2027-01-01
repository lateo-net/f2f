//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
)

func TestHookTextShapes(t *testing.T) {
	line, keep := hookText([]byte(`{"text":"Échec du build sur main"}`))
	if !keep || line != "Échec du build sur main" {
		t.Fatalf("text: %q keep=%v", line, keep)
	}
	if _, keep = hookText([]byte(`{"text":"  "}`)); keep {
		t.Fatal("blank text should be refused")
	}
	if _, keep = hookText([]byte(`not json`)); keep {
		t.Fatal("non-json should be refused")
	}
	if !hookIgnored([]byte(`{"zen":"keep"}`)) {
		t.Fatal("an unknown object should be ignored")
	}
	fail := []byte(`{"workflow_run":{"name":"CI\nnightly","conclusion":"failure","head_branch":"main","html_url":"http://example.test/run"}}`)
	line, keep = hookText(fail)
	if !keep || strings.Contains(line, "\n") || strings.Contains(line, "http://") {
		t.Fatalf("failure line: %q", line)
	}
	if !strings.Contains(line, "Échec du workflow CI nightly sur main") {
		t.Fatalf("failure line: %q", line)
	}
	if _, keep = hookText([]byte(`{"workflow_run":{"name":"CI","conclusion":"success","head_branch":"main"}}`)); keep {
		t.Fatal("a successful workflow should not be queued")
	}
	rel := []byte(`{"action":"published","release":{"tag_name":"v1.2.3","html_url":"https://example.test/v1.2.3"}}`)
	line, keep = hookText(rel)
	if !keep || line != "Nouvelle version v1.2.3 https://example.test/v1.2.3" {
		t.Fatalf("release: %q", line)
	}
	if _, keep = hookText([]byte(`{"action":"edited","release":{"tag_name":"v1"}}`)); keep {
		t.Fatal("an edited release should not be queued")
	}
	if safeHTTPS("https://user:pw@example.test/a") != "" {
		t.Fatal("userinfo should be dropped")
	}
}

func TestHookCreatorIngestAndLimits(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "f2f.db")
	st, err := storage.Open(dbPath)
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
	cid := testCommunityID()
	if err := st.CreateCommunity(cid, mod.ID, base64.StdEncoding.EncodeToString(testCommunityKey(cid).PublicKey)); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st, communities: map[string]*Community{}}
	announcePresence(t, s, cid, mod)
	announcePresence(t, s, cid, member)

	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	if rec := postHook(s, cid, member, "hook|enable"); rec.Code != http.StatusForbidden {
		t.Fatalf("member enable: %d %s", rec.Code, rec.Body.String())
	}
	rec := postHook(s, cid, mod, "hook|enable")
	if rec.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	var enabled struct {
		Enabled bool   `json:"enabled"`
		Token   string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &enabled); err != nil || !enabled.Enabled || !hookTokenOK(enabled.Token) {
		t.Fatalf("enable body: %s err %v", rec.Body.String(), err)
	}
	rawDB, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawDB, []byte(enabled.Token)) {
		t.Fatal("token stored in clear")
	}

	postIngest := func(token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/hook/"+token, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.8:9"
		got := httptest.NewRecorder()
		s.handleHookIngest(got, req)
		return got
	}
	if got := postIngest(enabled.Token, `{"text":"secret-phrase"}`); got.Code != http.StatusNoContent {
		t.Fatalf("text ingest: %d", got.Code)
	}
	if got := postIngest(enabled.Token, `{"workflow_run":{"name":"CI","conclusion":"success"}}`); got.Code != http.StatusNoContent {
		t.Fatalf("success ingest: %d", got.Code)
	}
	if got := postIngest("zzzz", `{"text":"nope"}`); got.Code != http.StatusNotFound {
		t.Fatalf("short token: %d", got.Code)
	}
	pulled := postHook(s, cid, mod, "hook|pull")
	var queue struct {
		Events []string `json:"events"`
	}
	if err := json.Unmarshal(pulled.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}
	if len(queue.Events) != 1 || queue.Events[0] != "secret-phrase" {
		t.Fatalf("pull: %s", pulled.Body.String())
	}
	again := postHook(s, cid, mod, "hook|pull")
	queue.Events = nil
	json.Unmarshal(again.Body.Bytes(), &queue)
	if len(queue.Events) != 0 {
		t.Fatalf("second pull: %s", again.Body.String())
	}
	if got := postIngest(enabled.Token, `{"text":"keep-me"}`); got.Code != http.StatusNoContent {
		t.Fatalf("notice before rotate: %d", got.Code)
	}
	rotated := postHook(s, cid, mod, "hook|rotate")
	var next struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rotated.Body.Bytes(), &next); err != nil || !hookTokenOK(next.Token) {
		t.Fatalf("rotate: %s err %v", rotated.Body.String(), err)
	}
	if got := postIngest(enabled.Token, `{"text":"old-address"}`); got.Code != http.StatusNotFound {
		t.Fatalf("old address: %d", got.Code)
	}
	enabled.Token = next.Token
	kept := postHook(s, cid, mod, "hook|pull")
	queue.Events = nil
	json.Unmarshal(kept.Body.Bytes(), &queue)
	if len(queue.Events) != 1 || queue.Events[0] != "keep-me" {
		t.Fatalf("rotate dropped a notice: %s", kept.Body.String())
	}
	if got := postIngest(enabled.Token, `{"workflow_run":{"name":"Build","conclusion":"failure","head_branch":"main","html_url":"https://example.test/run"}}`); got.Code != http.StatusNoContent {
		t.Fatalf("failure ingest: %d", got.Code)
	}
	for i := 0; i < hookRatePerHour; i++ {
		if got := postIngest(enabled.Token, `{"text":"more"}`); got.Code != http.StatusNoContent && got.Code != http.StatusTooManyRequests {
			t.Fatalf("burst %d: %d", i, got.Code)
		}
	}
	if got := postIngest(enabled.Token, `{"text":"overflow"}`); got.Code != http.StatusTooManyRequests {
		t.Fatalf("over the hour budget: %d", got.Code)
	}
	logText := buf.String()
	for _, secret := range []string{enabled.Token, "secret-phrase", "https://example.test/run"} {
		if strings.Contains(logText, secret) {
			t.Fatalf("log leaked %q in %q", secret, logText)
		}
	}
	if !strings.Contains(logText, "hook "+cid[:8]+" queued") {
		t.Fatalf("missing queued line in %q", logText)
	}

	if err := st.Ban(cid, mod.ID); err != nil {
		t.Fatal(err)
	}
	if rec := postHook(s, cid, mod, "hook|disable"); rec.Code != http.StatusForbidden {
		t.Fatalf("banned disable: %d", rec.Code)
	}
	if err := st.Unban(cid, mod.ID); err != nil {
		t.Fatal(err)
	}
	if rec := postHook(s, cid, mod, "hook|disable"); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body.String())
	}
	if got := postIngest(enabled.Token, `{"text":"after"}`); got.Code != http.StatusNotFound {
		t.Fatalf("disabled token: %d", got.Code)
	}
}

func TestHookMissBudget(t *testing.T) {
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Server{store: st, communities: map[string]*Community{}}
	for i := 0; i < hookFailPerMin; i++ {
		token := strings.Repeat("ab", 32)
		if i > 0 {
			token = strings.Repeat("cd", 31) + "0" + string(rune('a'+(i%6)))
		}
		if len(token) != 64 {
			token = strings.Repeat("ab", 32)
		}
		req := httptest.NewRequest(http.MethodPost, "/v1/hook/"+token, strings.NewReader(`{"text":"x"}`))
		req.RemoteAddr = "192.0.2.9:9"
		rec := httptest.NewRecorder()
		s.handleHookIngest(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("miss %d: %d", i, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/hook/"+strings.Repeat("ef", 32), strings.NewReader(`{"text":"x"}`))
	req.RemoteAddr = "192.0.2.9:9"
	rec := httptest.NewRecorder()
	s.handleHookIngest(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("over miss budget: %d", rec.Code)
	}
}

// TestHooksDisabledRefusesIngestAndEnable checks the administrator switch.
// A public notice receives 404, and the moderator cannot create a new address.
func TestHooksDisabledRefusesIngestAndEnable(t *testing.T) {
	st, err := storage.Open(filepath.Join(t.TempDir(), "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mod, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cid := testCommunityID()
	if err := st.CreateCommunity(cid, mod.ID, base64.StdEncoding.EncodeToString(testCommunityKey(cid).PublicKey)); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st, communities: map[string]*Community{}, hooksDisabled: true}
	announcePresence(t, s, cid, mod)
	req := httptest.NewRequest(http.MethodPost, "/v1/hook/"+strings.Repeat("ab", 32), strings.NewReader(`{"text":"x"}`))
	rec := httptest.NewRecorder()
	s.handleHookIngest(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("ingest: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postHook(s, cid, mod, "hook|enable"); rec.Code != http.StatusForbidden {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	status := postHook(s, cid, mod, "hook|status")
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"enabled":false`) {
		t.Fatalf("status: %d %s", status.Code, status.Body.String())
	}
}

// postHook sends one signed moderator hook action.
func postHook(s *Server, cid string, id *protocol.PeerIdentity, payload string) *httptest.ResponseRecorder {
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	body, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      id.ID,
		"payload":      payload,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/community/hook", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	s.handleCommunityHook(rec, req)
	return rec
}
