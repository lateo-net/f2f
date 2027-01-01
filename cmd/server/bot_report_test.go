//go:build linux

package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"f2f/internal/bot"
	"f2f/internal/index"
	"f2f/internal/protocol"
)

// TestWarnIssuesABotReportTicket checks that a model refusal at warn returns
// a ticket, and that censor, allow, and a keyword fallback do not.
func TestWarnIssuesABotReportTicket(t *testing.T) {
	s, cid := wallChainFixture(t)
	peer, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, peer)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "m"}}})
			return
		}
		var in struct {
			Prompt string `json:"prompt"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		reply := "YES"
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

	s.modLevel = "warn"
	rec := postModerate(s, cid, peer, "refus-clair", true)
	var warned struct {
		Action string `json:"action"`
		Ticket string `json:"ticket"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &warned) != nil || warned.Action != "warn" || len(warned.Ticket) != 32 {
		t.Fatalf("warn: %d %s", rec.Code, rec.Body.String())
	}
	rec = postModerate(s, cid, peer, "bonjour", true)
	if strings.Contains(rec.Body.String(), `"ticket"`) {
		t.Fatalf("allow returned a ticket: %s", rec.Body.String())
	}

	s.modLevel = "censor"
	s.modTextLimit = nil
	rec = postModerate(s, cid, peer, "refus-clair", true)
	if !strings.Contains(rec.Body.String(), `"action":"censor"`) || strings.Contains(rec.Body.String(), `"ticket"`) {
		t.Fatalf("censor: %s", rec.Body.String())
	}

	s.modLevel = "warn"
	s.ollama = nil
	s.modTextLimit = nil
	rec = postModerate(s, cid, peer, "spam", true)
	if !strings.Contains(rec.Body.String(), `"action":"warn"`) || strings.Contains(rec.Body.String(), `"ticket"`) {
		t.Fatalf("keyword warn: %s", rec.Body.String())
	}
}

// TestBotReportIsSignedByTheBot checks that a warn ticket stores one report
// under the bot identity, and that the ticket cannot be spent twice or by
// another member.
func TestBotReportIsSignedByTheBot(t *testing.T) {
	s, cid := wallChainFixture(t)
	author, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, author)
	announcePresence(t, s, cid, other)
	ticket := s.issueBotTicket(cid, author.ID)
	if ticket == "" {
		t.Fatal("ticket")
	}
	botPeer := s.botPeerID()
	if !protocol.ValidPeerIDHash(botPeer) {
		t.Fatalf("bot peer %q", botPeer)
	}
	blob, err := index.EncryptWall(testCommunitySecret, map[string]any{"ts": 10})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := index.EncryptWall(testCommunitySecret, map[string]any{"text": "attention", "ts": 10})
	if err != nil {
		t.Fatal(err)
	}
	posted := postChain(s, cid, author, "msg", "", msg)
	if posted.Code != http.StatusOK {
		t.Fatalf("msg: %d %s", posted.Code, posted.Body.String())
	}
	var tip struct {
		Tip string `json:"tip"`
	}
	json.Unmarshal(posted.Body.Bytes(), &tip)

	if rec := postBotReport(s, cid, other, tip.Tip, blob, ticket); rec.Code != http.StatusForbidden {
		t.Fatalf("other member: %d %s", rec.Code, rec.Body.String())
	}
	rec := postBotReport(s, cid, author, tip.Tip, blob, ticket)
	if rec.Code != http.StatusOK {
		t.Fatalf("bot report: %d %s", rec.Code, rec.Body.String())
	}
	_, records, err := s.store.ListWallRecords(cid)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[1].Kind != "report" || records[1].PeerID != botPeer {
		t.Fatalf("stored report: %+v", records)
	}
	if rec := postBotReport(s, cid, author, records[1].Hash, blob, ticket); rec.Code != http.StatusForbidden {
		t.Fatalf("reused ticket: %d %s", rec.Code, rec.Body.String())
	}
}

// postBotReport asks the server to append one bot-signed wall report.
func postBotReport(s *Server, cid string, id *protocol.PeerIdentity, prev string, raw []byte, ticket string) *httptest.ResponseRecorder {
	b64 := base64.StdEncoding.EncodeToString(raw)
	ts := time.Now().Unix()
	sig := id.Sign(cid, id.ID, ts, protocol.BotReportPayload(prev, b64, ticket))
	body, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      id.ID,
		"prev":         prev,
		"body":         b64,
		"ticket":       ticket,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/wall/bot-report", strings.NewReader(string(body)))
	req.RemoteAddr = "192.0.2.40:9"
	s.handleBotReport(rec, req)
	return rec
}
