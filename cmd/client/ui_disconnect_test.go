package main

import (
	"strings"
	"testing"
)

func TestUIDisconnectedBannerDetectsLocalFailures(t *testing.T) {
	for _, needle := range []string{
		`id="ui-disconnected"`, `data-t="ui_disconnected_title"`,
		`function noteUILocalFailure()`, `uiLocalFailures >= 2`,
		`fetch('/state', {cache: 'no-store'})`, `noteUILocalSuccess()`,
	} {
		if !strings.Contains(homePage, needle) {
			t.Fatalf("missing local disconnect fragment %q", needle)
		}
	}
}
