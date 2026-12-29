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

// TestExcerptUsesMemberGuides checks that a share question hits the user guide,
// a moderator question stays out of a member excerpt, and the admin guide is never quoted.
func TestExcerptUsesMemberGuides(t *testing.T) {
	share := Excerpt("comment partager un dossier", false)
	if !strings.Contains(share, "Partager des fichiers") || !strings.Contains(share, "Guide utilisateur") {
		t.Fatalf("share excerpt: %q", share)
	}
	if !strings.Contains(share, "Ne plus partager") || !strings.Contains(share, "huit sources") {
		t.Fatal("the share section should be sent whole")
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
