package guides

import (
	"strings"
	"testing"
)

// TestSplitSectionsKeepsHeadingHierarchy checks that level-3 headings become
// distinct sections and that their titles retain the parent heading.
func TestSplitSectionsKeepsHeadingHierarchy(t *testing.T) {
	markdown := "## Parent\n\nTexte parent\n\n### Enfant\n\nTexte enfant\n\n## Suivant\n\nAutre\n"
	got := splitSections(markdown)
	wantTitles := []string{"Parent", "Parent — Enfant", "Suivant"}
	wantBodies := []string{"Texte parent", "Texte enfant", "Autre"}
	if len(got) != len(wantTitles) {
		t.Fatalf("sections = %d, want %d: %+v", len(got), len(wantTitles), got)
	}
	for i := range got {
		if got[i].title != wantTitles[i] || got[i].body != wantBodies[i] {
			t.Errorf("section %d = %+v, want title %q and body %q", i, got[i], wantTitles[i], wantBodies[i])
		}
	}
}

// TestSplitSectionsIgnoresHeadingsInFences checks that an example heading in a
// fenced code block does not split the surrounding section.
func TestSplitSectionsIgnoresHeadingsInFences(t *testing.T) {
	markdown := "## Exemple\n\n```md\n### Faux titre\n```\n\nTexte\n"
	got := splitSections(markdown)
	if len(got) != 1 || got[0].title != "Exemple" || !strings.Contains(got[0].body, "### Faux titre") {
		t.Fatalf("fenced heading changed sections: %+v", got)
	}
}

// TestExcerptUsesCommunityItemsGuide checks that poll and idea questions select
// the dedicated guide instead of an unrelated chapter of the user guide.
func TestExcerptUsesCommunityItemsGuide(t *testing.T) {
	poll := Excerpt("Que peux-tu me dire sur les sondages ?", false)
	for _, want := range []string{"Community items", "Sondages", "deux à seize"} {
		if !strings.Contains(poll, want) {
			t.Errorf("poll excerpt lacks %q: %q", want, poll)
		}
	}
	if strings.Contains(poll, "Chat et mur") {
		t.Fatalf("poll question selected an unrelated chapter: %q", poll)
	}

	vote := Excerpt("Comment voter dans un sondage ?", false)
	if !strings.Contains(vote, "Community items") || !strings.Contains(vote, "Voter") {
		t.Fatalf("vote excerpt = %q", vote)
	}

	idea := Excerpt("Comment publier une idée anonyme ?", false)
	if !strings.Contains(idea, "Community items") || !strings.Contains(idea, "Boîte à idées") || !strings.Contains(idea, "anonyme") {
		t.Fatalf("idea excerpt = %q", idea)
	}
}

// TestExcerptUsesVoiceGuide checks that a voice security question selects the
// dedicated guide instead of an unrelated chapter of the user guide.
func TestExcerptUsesVoiceGuide(t *testing.T) {
	got := Excerpt("que voit le serveur pendant un appel vocal", false)
	for _, want := range []string{"Appels vocaux", "Ce que le serveur voit", "métadonnées de routage"} {
		if !strings.Contains(got, want) {
			t.Errorf("voice excerpt lacks %q: %q", want, got)
		}
	}
	if strings.Contains(got, "Guide administrateur") {
		t.Fatalf("admin text leaked into a voice excerpt: %q", got)
	}
}
