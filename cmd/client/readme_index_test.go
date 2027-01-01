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
	for _, want := range []string{`data-doc="docs/administrateurs/ADMIN-GUIDE.md"`, `data-doc="docs/administrateurs/CONFIG.md"`, `data-doc="docs/utilisateurs/COMMUNITY-ITEMS.md"`, `data-doc="docs/utilisateurs/VOICE.md"`, `data-doc="docs/utilisateurs/FILES.md"`} {
		if !strings.Contains(html, want) {
			t.Errorf("README link %q was not rewritten: %s", want, html)
		}
	}
	if strings.Contains(html, "SHARED-HOSTING.md") {
		t.Fatalf("README still lists the archived shared-hosting guide: %s", html)
	}
}
