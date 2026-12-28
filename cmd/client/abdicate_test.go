package main

import (
	"strings"
	"testing"
)

// TestAbdicateSlashCommandName checks the new command at both dispatch layers.
func TestAbdicateSlashCommandName(t *testing.T) {
	for _, message := range []string{"/abdicate", "/abdicate abcdefgh"} {
		if !botCommand(message) {
			t.Fatalf("%s should be handled as a peer action", message)
		}
	}
	if botCommand("/transfer abcdefgh") {
		t.Fatal("the old slash command should not remain a peer action")
	}

	var c Client
	if _, ok := c.runPeerActionCommand("", "/abdicate"); !ok {
		t.Fatal("the client did not recognize /abdicate")
	}
	if _, ok := c.runPeerActionCommand("", "/transfer abcdefgh"); ok {
		t.Fatal("the client still recognized /transfer")
	}
}

// TestAbdicateComposerSuggestions checks the visible command and its translation key.
func TestAbdicateComposerSuggestions(t *testing.T) {
	if !strings.Contains(homePage, "['/abdicate', 'cmd_abdicate']") {
		t.Fatal("the composer does not suggest /abdicate")
	}
	if strings.Contains(homePage, "['/transfer', 'cmd_transfer']") {
		t.Fatal("the composer still suggests the old command")
	}
	if !strings.Contains(homePage, "unban|abdicate") || !strings.Contains(homePage, "'abdicate'") {
		t.Fatal("the composer does not recognize abdicate as a moderation action")
	}
}
