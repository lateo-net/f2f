package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"f2f/internal/i18n"
	"f2f/internal/protocol"
)

// TestIncomingChatMasksInsult checks the room stores the mask, and a file offer keeps its name.
func TestIncomingChatMasksInsult(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "community-1"
	c.peers[cid] = []PeerView{{PeerID: "peer-1234"}}
	c.handleChat("peer-1234", cid, []byte("CHAT salut connard"))
	fr := "\n\n*" + i18n.T("fr_FR", "filter_note") + "*"
	if got := c.chat[cid][0].Text; got != "salut ***"+fr {
		t.Fatalf("room: %q", got)
	}
	c.handleChat("peer-1234", cid, []byte("PM FILEOFFER connard.txt 12"))
	if got := c.pm["peer-1234"][0].Text; got != "FILEOFFER connard.txt 12" {
		t.Fatalf("offer: %q", got)
	}
	c.config.Language = "en_US"
	c.handleChat("peer-1234", cid, []byte("CHAT fuck connard"))
	en := "\n\n*" + i18n.T("en_US", "filter_note") + "*"
	if got := c.chat[cid][1].Text; got != "*** connard"+en {
		t.Fatalf("english list: %q", got)
	}
}

// TestModeratorWordFilterWins checks the server flag and the moderator override.
// An explicit on masks even when the server is off, and an explicit off leaves the words.
// Masking the same text again does not add a second note.
func TestModeratorWordFilterWins(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const cid = "community-1"
	c.peers[cid] = []PeerView{{PeerID: "peer-1234"}}
	c.filterWords = false
	c.handleChat("peer-1234", cid, []byte("CHAT salut connard"))
	if got := c.chat[cid][0].Text; got != "salut connard" {
		t.Fatalf("server off: %q", got)
	}
	c.wordFilter = map[string]string{cid: "on"}
	c.handleChat("peer-1234", cid, []byte("CHAT salut connard"))
	noted := c.chat[cid][1].Text
	if !strings.HasPrefix(noted, "salut ***") || !strings.Contains(noted, i18n.T("fr_FR", "filter_note")) {
		t.Fatalf("moderator on: %q", noted)
	}
	c.filterWords = true
	c.wordFilter[cid] = "off"
	c.handleChat("peer-1234", cid, []byte("CHAT salut connard"))
	if got := c.chat[cid][2].Text; got != "salut connard" {
		t.Fatalf("moderator off: %q", got)
	}
	c.wordFilter[cid] = "on"
	c.handleChat("peer-1234", cid, []byte("CHAT "+noted))
	if got := c.chat[cid][3].Text; got != noted {
		t.Fatalf("second note: %q", got)
	}
	c.filterWords = false
	if got := c.maskChat("", "salut connard"); got != "salut connard" {
		t.Fatalf("empty community follows the server: %q", got)
	}
}

// TestWallReviewWhenTheModelIsUp checks allow, warn, refusal, and a missed check.
// With the badge off, nothing is asked. A missed check does not publish.
func TestWallReviewWhenTheModelIsUp(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const secret = "review-test-secret-with-24ch"
	cid := protocol.CommunityID("community", secret)
	c.config.Communities = []CommunityConfig{{ID: cid, Name: "community", Secret: secret}}
	if c.identity == nil {
		id, err := protocol.NewPeerIdentity()
		if err != nil {
			t.Fatal(err)
		}
		c.identity = id
	}
	var calls int
	var saw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/moderate-text" {
			http.NotFound(w, r)
			return
		}
		calls++
		var req struct {
			Text               string `json:"text"`
			Signature          string `json:"signature"`
			CommunitySignature string `json:"community_signature"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if req.Signature == "" || req.CommunitySignature == "" || strings.Contains(req.Text, "[[img:") {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		saw = req.Text
		action := "allow"
		switch {
		case strings.Contains(req.Text, "refus"):
			action = "censor"
		case strings.Contains(req.Text, "attention"):
			action = "warn"
		case strings.Contains(req.Text, "muet"):
			action = "unavailable"
		}
		json.NewEncoder(w).Encode(map[string]string{"action": action})
	}))
	defer srv.Close()
	c.config.ServerURL = srv.URL

	if _, err := c.postReviewedWall(cid, "bonjour"); err != nil {
		t.Fatal(err)
	}
	if calls != 0 || len(c.wall[cid]) != 1 {
		t.Fatalf("badge off: calls=%d wall=%d", calls, len(c.wall[cid]))
	}

	c.ollamaOn = true
	c.ollamaUp = true
	if _, err := c.postReviewedWall(cid, "encore bonjour"); err != nil || calls != 1 {
		t.Fatalf("allow: %v calls=%d", err, calls)
	}
	if _, err := c.postReviewedWall(cid, "mot refus"); err != errWallBlocked || len(c.wall[cid]) != 2 {
		t.Fatalf("censor: %v wall=%d", err, len(c.wall[cid]))
	}
	warn, err := c.postReviewedWall(cid, "attention")
	if err != nil || !warn || c.wall[cid][len(c.wall[cid])-1].Text != "attention" {
		t.Fatalf("warn: %v %v %+v", warn, err, c.wall[cid])
	}
	if len(c.wallQueue[cid]) != 0 {
		for _, job := range c.wallQueue[cid] {
			if job.Bot {
				t.Fatal("a warn without a ticket must not queue a bot report")
			}
		}
	}
	if _, err := c.postReviewedWall(cid, "mode muet"); err != errWallReviewDown || len(c.wall[cid]) != 3 {
		t.Fatalf("down: %v wall=%d", err, len(c.wall[cid]))
	}
	if strings.Contains(saw, "[[img:") {
		t.Fatal(saw)
	}
}

// TestWarnTicketQueuesABotReport checks that a warn ticket becomes a queued
// report marked for the bot, aimed at the post that was just published.
func TestWarnTicketQueuesABotReport(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	const secret = "review-test-secret-with-24ch"
	cid := protocol.CommunityID("community", secret)
	c.config.Communities = []CommunityConfig{{ID: cid, Name: "community", Secret: secret}}
	if c.identity == nil {
		id, err := protocol.NewPeerIdentity()
		if err != nil {
			t.Fatal(err)
		}
		c.identity = id
	}
	const ticket = "0123456789abcdef0123456789abcdef"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/moderate-text":
			json.NewEncoder(w).Encode(map[string]string{"action": "warn", "ticket": ticket})
		case "/v1/presence":
			w.WriteHeader(http.StatusNoContent)
		default:
			// The upload may fail in this test. The queued job is what matters.
			http.Error(w, "no wall", http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	c.config.ServerURL = srv.URL
	c.ollamaOn = true
	warn, err := c.postReviewedWall(cid, "attention")
	if err != nil || !warn {
		t.Fatalf("warn: %v %v", warn, err)
	}
	if len(c.wall[cid]) != 1 || c.wall[cid][0].Text != "attention" {
		t.Fatalf("wall: %+v", c.wall[cid])
	}
	var found bool
	for _, job := range c.wallQueue[cid] {
		if job.Bot && job.Ticket == ticket && job.Kind == "report" {
			found = true
			var op struct {
				TS int64 `json:"ts"`
			}
			if json.Unmarshal(job.Plain, &op) != nil || op.TS != c.wall[cid][0].TS {
				t.Fatalf("report target: %s", job.Plain)
			}
		}
	}
	if !found {
		t.Fatalf("bot report was not queued: %+v", c.wallQueue[cid])
	}
}

// TestBotReportUsesTheBotAvatar checks that a report signed by the server bot
// is shown with the bot name and the bot picture.
func TestBotReportUsesTheBotAvatar(t *testing.T) {
	for _, want := range []string{
		"function isBotPeer(id)",
		"state.bot_peer && id === state.bot_peer",
		"if (isBotPeer(peer)) return T.bot",
		"if (isBotPeer(id)) src = imageSrc(state && state.bot_avatar)",
	} {
		if !strings.Contains(homePage, want) {
			t.Fatalf("missing %s", want)
		}
	}
}
