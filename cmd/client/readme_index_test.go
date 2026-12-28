package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestReadmeIndexUsesDocumentationLinks checks that the index links to
// Markdown guides instead of exposing a JSON file as a dead documentation link.
func TestReadmeIndexUsesDocumentationLinks(t *testing.T) {
	root := filepath.Join("..", "..")
	html, err := renderManual(root, "README.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, `href="examples/self-hosted/f2f-server.json"`) {
		t.Fatalf("README still links to an unserved JSON file: %s", html)
	}
	for _, want := range []string{`data-doc="docs/ADMIN-GUIDE.md"`, `data-doc="docs/COMMUNITY-ITEMS.md"`} {
		if !strings.Contains(html, want) {
			t.Errorf("README link %q was not rewritten: %s", want, html)
		}
	}
}
