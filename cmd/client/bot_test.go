package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestLocalBotDropsFilesAndMemory checks the retired commands and the diag lines.
func TestLocalBotDropsFilesAndMemory(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	help := c.localBot("fr_FR", "/help")
	if strings.Contains(help, "/files") || strings.Contains(help, "/memory") || !strings.Contains(help, "/status") || !strings.Contains(help, "/diag") {
		t.Fatalf("help: %q", help)
	}
	if !strings.Contains(help, "Commandes disponibles") {
		t.Fatalf("french help: %q", help)
	}
	en := c.localBot("en_US", "/help")
	if !strings.Contains(en, "Available commands") || strings.Contains(en, "Commandes disponibles") {
		t.Fatalf("english help: %q", en)
	}
	if strings.Contains(c.localBot("", "/files"), "Download") {
		t.Fatal("/files should no longer search")
	}
	if strings.Contains(c.localBot("", "/memory"), "mémoire des index") {
		t.Fatal("/memory should no longer be a command")
	}
	if strings.Contains(c.localBot("", "pourquoi le partage est refusé"), "Diagnostic") {
		t.Fatal("a question must not become a diagnostic")
	}
	if !strings.Contains(c.localBot("", "/diag"), "Diagnostic") {
		t.Fatal("/diag should stay a diagnostic")
	}
	if !strings.Contains(help, "/clear") || !strings.Contains(help, "/info part") || !strings.Contains(help, "/info api") {
		t.Fatal("/clear, /info and /info api should be listed in the help")
	}
	if !strings.Contains(c.localBot("", "/info api"), "/v1/presence") {
		t.Fatal("/info api should name the main protocol endpoints")
	}
	if !strings.Contains(c.localBot("", "/info mem"), "injoignable") {
		t.Fatal("/info should explain that the server is down")
	}
	c.appendPM("", "bot", "bot", "bonjour")
	c.appendPM("", "bob", "bob", "salut")
	c.clearBotChat("")
	if len(c.pm["bot"]) != 0 {
		t.Fatal("the assistant thread should be empty")
	}
	if len(c.pm["bob"]) != 1 || c.pm["bob"][0].Text != "salut" {
		t.Fatal("another conversation should stay")
	}
	if !clearCommand(" /Clear ") || clearCommand("/clear maintenant") {
		t.Fatal("only the exact command clears the thread")
	}
	c.mu.Lock()
	c.serverLatency = 40 * time.Millisecond
	c.conns["abc"] = nil
	c.relayMode = map[string]map[string]bool{"community": {"def": true}}
	c.mu.Unlock()
	got := c.localDiag(25 * time.Millisecond)
	if !strings.Contains(got, "| Indicateur | Valeur |") || !strings.Contains(got, "Latence de la commande") || !strings.Contains(got, "25 ms") || !strings.Contains(got, "40 ms") {
		t.Fatalf("latency: %q", got)
	}
	if !strings.Contains(got, "1 directe(s), 1 en relais") {
		t.Fatalf("links: %q", got)
	}
}

func TestBotClearKeepsOtherCommunityHistory(t *testing.T) {
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.appendPM("community-a", "bot", "bot", "a")
	c.appendPM("community-b", "bot", "bot", "b")
	c.clearBotChat("community-a")
	messages := c.pm["bot"]
	if len(messages) != 1 || messages[0].CommunityID != "community-b" || messages[0].Text != "b" {
		t.Fatalf("cross-community bot history was cleared: %+v", messages)
	}
}

// TestBotUIRejectsUnknownCommunity ensures that a stale request cannot be
// redirected to the first joined community for a bot or moderation action.
func TestBotUIRejectsUnknownCommunity(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.config.Communities = []CommunityConfig{{Name: "one", ID: "one"}, {Name: "two", ID: "two"}}
	req := httptest.NewRequest(http.MethodPost, "/bot", strings.NewReader(`{"community":"missing","message":"hello"}`))
	rec := httptest.NewRecorder()
	c.handleBotUI(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown community status = %d", rec.Code)
	}
	if len(c.pm["bot"]) != 0 {
		t.Fatalf("unknown community created bot history: %+v", c.pm["bot"])
	}
}
