package main

import (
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
	c.mu.Lock()
	c.serverLatency = 40 * time.Millisecond
	c.conns["abc"] = nil
	c.relayMode["def"] = true
	c.mu.Unlock()
	got := c.localDiag(25 * time.Millisecond)
	if !strings.Contains(got, "Latence de la commande : 25 ms") || !strings.Contains(got, "40 ms") {
		t.Fatalf("latency: %q", got)
	}
	if !strings.Contains(got, "1 directe(s), 1 en relais") {
		t.Fatalf("links: %q", got)
	}
}
