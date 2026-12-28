package main

import (
	"strings"
	"testing"
)

// TestWallContentAndComposerAreSeparate checks that the Wall display and its
// publication form are distinct sections, like the other community panels.
func TestWallContentAndComposerAreSeparate(t *testing.T) {
	content := strings.Index(homePage, `class="card wall-content"`)
	composer := strings.Index(homePage, `id="wall-composer-section"`)
	form := strings.Index(homePage, `id="form-wall"`)
	if content < 0 || composer < 0 || form < 0 || content > composer || composer > form {
		t.Fatal("Wall content and composer are not separate sections")
	}
	if !strings.Contains(homePage, `id="wall-composer-section" class="dropdown community-composer" open`) {
		t.Fatal("Wall composer is not a collapsible section")
	}
	if !strings.Contains(homePage, `wallComposerSection.hidden = none || locked || banned`) {
		t.Fatal("Wall composer visibility is not synchronized with its state")
	}
}
