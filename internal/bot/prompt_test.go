package bot

import (
	"strings"
	"testing"
)

// TestBuildPromptKeepsTheExcerpt checks that a matched passage is available
// and that a question outside f2f is not sent back to the guides.
func TestBuildPromptKeepsTheExcerpt(t *testing.T) {
	with := BuildPrompt("abcd1234", "", "partager", "## Guide utilisateur — Partager des fichiers\nChoisis un dossier.")
	if !strings.Contains(with, "Partager des fichiers") || !strings.Contains(with, "Choisis un dossier.") {
		t.Fatalf("excerpt missing: %q", with)
	}
	if !strings.Contains(with, "n'importe quel sujet") || !strings.Contains(with, "sans ramener la conversation vers f2f") {
		t.Fatalf("prompt should allow a general answer: %q", with)
	}
	if !strings.Contains(with, "friend to friend") || !strings.Contains(with, "pas face to face") {
		t.Fatalf("prompt should name f2f as friend to friend: %q", with)
	}
	miss := BuildPrompt("abcd1234", "", "xyz", "")
	if !strings.Contains(miss, "aucun passage correspondant") || !strings.Contains(miss, "n'invente pas") {
		t.Fatalf("miss: %q", miss)
	}
	if strings.Contains(miss, "Dis-le, et oriente") {
		t.Fatal("a missing passage must not be the only allowed answer")
	}
	if !strings.Contains(with, "Réponds brièvement") {
		t.Fatal("the standard prompt should keep a brief answer")
	}
}

// TestBuildExpertPromptAsksForAFullAnswer checks that the expert prompt
// keeps the same guides and asks for a complete reply.
func TestBuildExpertPromptAsksForAFullAnswer(t *testing.T) {
	got := BuildExpertPrompt("abcd1234", "", "partager", "## Guide utilisateur — Partager des fichiers\nChoisis un dossier.")
	if !strings.Contains(got, "Choisis un dossier.") || !strings.Contains(got, "friend to friend") {
		t.Fatalf("expert prompt: %q", got)
	}
	if !strings.Contains(got, "Réponds de façon complète") || strings.Contains(got, "Réponds brièvement") {
		t.Fatalf("expert reply rule: %q", got)
	}
}
