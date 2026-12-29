//go:build linux

package main

import (
	"strings"
	"testing"
	"time"
)

// TestBotPeersUsesMarkdownTable checks that the existing peer information is
// retained in a table rather than in bullet lines.
func TestBotPeersUsesMarkdownTable(t *testing.T) {
	now := time.Now().Unix()
	s := &Server{communities: map[string]*Community{
		"cid": {peers: map[string]*PeerInfo{
			"abcdefgh": {PeerID: "abcdefgh", Name: "Alice", Endpoint: "10.0.0.2:9", LastSeen: now - 2, Version: "1.2.3"},
			"ijklmnop": {PeerID: "ijklmnop", Endpoint: "10.0.0.3:9", LastSeen: now - 3},
		}},
	}}
	got := s.botPeers("cid")
	for _, want := range []string{
		"| Pseudonyme | Identifiant | Endpoint | Dernière vue | Version |",
		"| --- | --- | --- | --- | --- |",
		"Alice", "abcdefgh", "10.0.0.2:9", "1.2.3", "unknown",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "- Alice") {
		t.Fatalf("peers still use bullet formatting: %q", got)
	}
}

// TestHelpUsesMarkdownTable checks both localized help replies.
func TestHelpUsesMarkdownTable(t *testing.T) {
	s := &Server{}
	for _, tc := range []struct {
		lang   string
		header string
	}{
		{lang: "fr_FR", header: "| Commande | Description |"},
		{lang: "en_US", header: "| Command | Description |"},
	} {
		got := s.handleBotMessage("cid", "alice", "/help", tc.lang)
		if !strings.Contains(got, tc.header) || !strings.Contains(got, "| --- | --- |") {
			t.Fatalf("%s help is not a Markdown table: %q", tc.lang, got)
		}
	}
}
