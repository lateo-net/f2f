package main

import (
	"strings"
	"testing"
)

// TestApplicationTabOrder checks the user-facing order of the application tabs.
func TestApplicationTabOrder(t *testing.T) {
	start := strings.Index(homePage, `<nav class="tabs"`)
	if start < 0 {
		t.Fatal("tab navigation is missing")
	}
	end := strings.Index(homePage[start:], `</nav>`)
	if end < 0 {
		t.Fatal("tab navigation is not closed")
	}
	nav := homePage[start : start+end]
	expected := []string{"wall", "pm", "room", "polls", "ideas", "transfers", "settings"}
	from := 0
	for _, name := range expected {
		needle := `data-tab="` + name + `"`
		rel := strings.Index(nav[from:], needle)
		if rel < 0 {
			t.Fatalf("tab %q is missing or out of order in %s", name, nav)
		}
		from += rel + len(needle)
	}
}
