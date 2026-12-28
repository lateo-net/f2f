package main

import (
	"strings"
	"testing"
)

// TestWallEnterIsNewlineNotSubmit checks that the Wall textarea keeps the
// native Enter behavior shared with the poll and idea forms.
func TestWallEnterIsNewlineNotSubmit(t *testing.T) {
	for _, forbidden := range []string{
		`wallTextarea().addEventListener('keydown'`,
		`form.requestSubmit()`,
	} {
		if strings.Contains(homePage, forbidden) {
			t.Fatalf("Wall Enter still submits the form: %q", forbidden)
		}
	}
	if !strings.Contains(homePage, "only the Send button submits the form") {
		t.Fatal("Wall Enter behavior is not documented in the page script")
	}
}
