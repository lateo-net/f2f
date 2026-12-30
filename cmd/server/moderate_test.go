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
	"strings"
	"testing"
	"time"

	"f2f/internal/bot"
	"f2f/internal/protocol"
)

// TestModelSaysNoOnlyOnAWholeWord checks NOTICE and NOT are not refusals, and NON is.
func TestModelSaysNoOnlyOnAWholeWord(t *testing.T) {
	if modelSaysNo("NOTICE") || modelSaysNo("NOT really") || modelSaysNo("YES") || modelSaysNo("YES. NON n'est pas la réponse") {
		t.Fatal("a longer word or a later NON was taken as a refusal")
	}
	if !modelSaysNo("NO") || !modelSaysNo("No.") || !modelSaysNo("NON, ce n'est pas acceptable") || !modelSaysNo("**NO**") {
		t.Fatal("a real refusal was missed")
	}
}

// TestModerateTextRequiresASignature checks the review route.
// The text and the rule stay out of the log. A missing signature is refused.
// When the model is up, only a whole NO applies the level. A dead model does not publish a guess.
func TestModerateTextRequiresASignature(t *testing.T) {
	s, cid := wallChainFixture(t)
	const secret = "règle-secrète-ne-pas-journaliser"
	if err := s.store.SetSetting("mod_prompt", secret); err != nil {
		t.Fatal(err)
	}
	peer, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, peer)
	s.modLevel = "censor"
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "m"}}})
			return
		}
		var in struct {
			Prompt string `json:"prompt"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		reply := "YES"
		if strings.Contains(in.Prompt, "gros-mot") {
			reply = "NOTICE"
		}
		if strings.Contains(in.Prompt, "refus-clair") {
			reply = "NO"
		}
		json.NewEncoder(w).Encode(map[string]string{"response": reply})
	}))
	defer up.Close()
	s.ollama = bot.New(up.URL, "m")
	if !s.ollama.Healthy() {
		t.Fatal("probe")
	}

	if rec := postModerate(s, cid, peer, "refus-clair", false); rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned: %d %s", rec.Code, rec.Body.String())
	}
	rec := postModerate(s, cid, peer, "bonjour", true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"action":"allow"`) {
		t.Fatalf("allow: %d %s", rec.Code, rec.Body.String())
	}
	rec = postModerate(s, cid, peer, "gros-mot", true)
	if !strings.Contains(rec.Body.String(), `"action":"allow"`) {
		t.Fatalf("NOTICE must not censor: %s", rec.Body.String())
	}
	rec = postModerate(s, cid, peer, "refus-clair", true)
	if !strings.Contains(rec.Body.String(), `"action":"censor"`) {
		t.Fatalf("NO: %s", rec.Body.String())
	}
	if strings.Contains(buf.String(), secret) || strings.Contains(buf.String(), "refus-clair") || strings.Contains(buf.String(), "bonjour") {
		t.Fatalf("text leaked: %s", buf.String())
	}

	s.modTextLimit = nil
	down := bot.New("http://127.0.0.1:9", "m")
	s.ollama = down
	rec = postModerate(s, cid, peer, "bonjour", true)
	if !strings.Contains(rec.Body.String(), `"action":"unavailable"`) {
		t.Fatalf("down: %s", rec.Body.String())
	}
}

// TestModerateTextRateLimit checks the burst, then a refusal, without calling a model.
func TestModerateTextRateLimit(t *testing.T) {
	s, cid := wallChainFixture(t)
	peer, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, peer)
	s.modLevel = "off"
	for i := 0; i < 4; i++ {
		if rec := postModerate(s, cid, peer, "bonjour", true); rec.Code != http.StatusOK {
			t.Fatalf("burst %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if rec := postModerate(s, cid, peer, "bonjour", true); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("after burst: %d %s", rec.Code, rec.Body.String())
	}
}

// TestModerateTextRequiresMembership refuses a signed review from a peer who has not joined.
func TestModerateTextRequiresMembership(t *testing.T) {
	s, cid := wallChainFixture(t)
	peer, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	s.modLevel = "off"
	if rec := postModerate(s, cid, peer, "bonjour", true); rec.Code != http.StatusForbidden {
		t.Fatalf("not a member: %d %s", rec.Code, rec.Body.String())
	}
}

// postModerate sends one review. signed controls whether the body carries a real signature.
func postModerate(s *Server, cid string, peer *protocol.PeerIdentity, text string, signed bool) *httptest.ResponseRecorder {
	ts := time.Now().Unix()
	payload := protocol.ModeratePurposePayload(text, "post")
	body := map[string]any{
		"text":         text,
		"purpose":      "post",
		"community_id": cid,
		"peer_id":      peer.ID,
		"timestamp":    ts,
		"public_key":   base64.StdEncoding.EncodeToString(peer.PublicKey),
	}
	if signed {
		sig := peer.Sign(cid, peer.ID, ts, []byte(payload))
		body["signature"] = base64.StdEncoding.EncodeToString(sig)
		body["community_signature"] = testCommunityProof(cid, peer, ts, payload)
	}
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/v1/moderate-text", bytes.NewReader(b))
	req.RemoteAddr = "192.0.2.40:9"
	rec := httptest.NewRecorder()
	s.handleModerateText(rec, req)
	return rec
}
