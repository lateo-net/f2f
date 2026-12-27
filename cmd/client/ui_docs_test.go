package main

import (
	"strings"
	"testing"
)

// TestDocumentationLinkIsOutsideTabs checks that Documentation is a separate
// discreet link rather than an application tab.
func TestDocumentationLinkIsOutsideTabs(t *testing.T) {
	if strings.Contains(homePage, `data-tab="docs"`) {
		t.Fatal("Documentation is still exposed as a tab")
	}
	if !strings.Contains(homePage, `id="docs-link"`) {
		t.Fatal("documentation link is missing")
	}
	navEnd := strings.Index(homePage, `</nav>`)
	link := strings.Index(homePage, `id="docs-link"`)
	if navEnd < 0 || link < 0 || link < navEnd {
		t.Fatal("documentation link is not outside the tabs")
	}
	if !strings.Contains(homePage, "const tabs = ['wall','pm','room','polls','ideas','transfers','settings'];") {
		t.Fatal("Documentation is still present in the tabs array")
	}
}
