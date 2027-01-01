package guides

import (
	"strings"
	"testing"
)

// TestEmbeddedGuidesMatchTheProject checks that the binary contains the user guide
// and that a parent path cannot be read.
func TestEmbeddedGuidesMatchTheProject(t *testing.T) {
	body, err := Files.ReadFile("docs/utilisateurs/USER-GUIDE.md")
	if err != nil || !strings.Contains(string(body), "# Guide utilisateur") {
		t.Fatalf("embedded user guide: %v", err)
	}
	if _, ok := Read("../docs/utilisateurs/USER-GUIDE.md"); ok {
		t.Fatal("parent path was accepted")
	}
	voice, err := Files.ReadFile("docs/utilisateurs/VOICE.md")
	if err != nil || !strings.Contains(string(voice), "# Appels vocaux") {
		t.Fatalf("embedded voice guide: %v", err)
	}
	files, err := Files.ReadFile("docs/utilisateurs/FILES.md")
	if err != nil || !strings.Contains(string(files), "## Partager des fichiers") {
		t.Fatalf("embedded files guide: %v", err)
	}
	config, err := Files.ReadFile("docs/administrateurs/CONFIG.md")
	if err != nil || !strings.Contains(string(config), "# Configuration du serveur") {
		t.Fatalf("embedded config guide: %v", err)
	}
	ids := IDs()
	found := false
	for _, id := range ids {
		if id == "docs/administrateurs/ADMIN-GUIDE.md" {
			found = true
		}
	}
	if !found {
		t.Fatal("admin guide should be embedded for the documentation tab")
	}
	for _, id := range ids {
		if strings.Contains(id, "SHARED-HOSTING.md") || strings.Contains(id, "/archives/") {
			t.Fatalf("archived guide should stay out of the binary: %s", id)
		}
	}
}

// TestExcerptUsesMemberGuides checks that a share question hits the files guide,
// a moderator question stays out of a member excerpt, and the admin guide is never quoted.
func TestExcerptUsesMemberGuides(t *testing.T) {
	share := Excerpt("comment partager un dossier", false)
	if !strings.Contains(share, "Partager des fichiers") || !strings.Contains(share, "Fichiers") {
		t.Fatalf("share excerpt: %q", share)
	}
	if !strings.Contains(share, "Ne plus partager") {
		t.Fatal("the share section should be sent whole")
	}
	search := Excerpt("combien de sources pour un téléchargement", false)
	if !strings.Contains(search, "huit sources") {
		t.Fatalf("search excerpt: %q", search)
	}
	if strings.Contains(share, "Guide administrateur") || strings.Contains(share, "cert_t") {
		t.Fatalf("admin text leaked into a member excerpt: %q", share)
	}
	member := Excerpt("combien de temps dure le silence", false)
	if strings.Contains(member, "30 minutes") {
		t.Fatalf("moderator detail was given to a member: %q", member)
	}
	mod := Excerpt("combien de temps dure le silence", true)
	if !strings.Contains(mod, "30 minutes") || !strings.Contains(mod, "Guide du modérateur") {
		t.Fatalf("moderator excerpt: %q", mod)
	}
	hook := Excerpt("activer un webhook de forge", false)
	if !strings.Contains(hook, "Webhooks") {
		t.Fatalf("webhook excerpt: %q", hook)
	}
	if got := Excerpt("nginx SELinux", false); strings.Contains(got, "cert_t") || strings.Contains(got, "SELinux") {
		t.Fatalf("admin guide was quoted: %q", got)
	}
}
