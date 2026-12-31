package main

import (
	"strings"
	"testing"
)

// TestDocumentationButtonSitsBetweenReportsAndTerms checks that Documentation
// is a separate button between the reports and Conditions controls.
func TestDocumentationButtonSitsBetweenReportsAndTerms(t *testing.T) {
	start := strings.Index(homePage, `<div class="topbar">`)
	row := strings.Index(homePage, `<div class="status-row">`)
	if start < 0 || row < start {
		t.Fatal("title row should precede the status row")
	}
	head := homePage[start:row]
	reportsAt := strings.Index(head, `id="reports-open"`)
	docsAt := strings.Index(head, `id="docs-link"`)
	termsAt := strings.Index(head, `id="terms-open"`)
	if reportsAt < 0 || docsAt < reportsAt || termsAt < docsAt {
		t.Fatalf("documentation button must be between reports and Conditions: %s", head)
	}
	if !strings.Contains(head, `<button type="button" class="action-button action-secondary" id="docs-link"`) {
		t.Fatal("Documentation must be a button in the title row")
	}
	if strings.Contains(homePage, `class="docs-link"`) || strings.Contains(homePage, `href="#docs"`) {
		t.Fatal("the old fixed documentation link is still present")
	}
	if strings.Contains(homePage, `data-tab="docs"`) {
		t.Fatal("Documentation is still exposed as a tab")
	}
	if !strings.Contains(homePage, "const tabs = ['wall','pm','room','polls','ideas','transfers','settings'];") {
		t.Fatal("Documentation is still present in the tabs array")
	}
}
