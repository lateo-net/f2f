package bot

import (
	"strings"
	"testing"
)

// TestFitPromptDropsOldHistoryFirst checks that a tight window removes the oldest
// turns and keeps the current question.
func TestFitPromptDropsOldHistoryFirst(t *testing.T) {
	parts := PromptParts{
		Community: "abcd1234",
		History: []string{
			"User: " + strings.Repeat("ancien ", 80),
			"Bot: " + strings.Repeat("réponse ", 80),
			"User: question actuelle",
		},
		UserMsg: "question actuelle",
	}
	fitted, ok := FitPrompt(parts, 512)
	if !ok {
		t.Fatal("the current question should still fit")
	}
	if !fitted.DroppedHistory {
		t.Fatal("old history should have been dropped")
	}
	got := fitted.Parts.Render()
	if strings.Contains(got, "ancien") {
		t.Fatalf("oldest turn still present: %q", got)
	}
	if !strings.Contains(got, "question actuelle") {
		t.Fatalf("current question missing: %q", got)
	}
}

// TestFitPromptShortensDocumentation checks that a long excerpt is reduced
// after history alone cannot free enough room.
func TestFitPromptShortensDocumentation(t *testing.T) {
	parts := PromptParts{
		Community:     "abcd1234",
		UserMsg:       "partager",
		Documentation: "## Guide utilisateur — Partager\n" + strings.Repeat("détail ", 400) + "\n\n## Guide utilisateur — Suite\n" + strings.Repeat("autre ", 400),
	}
	fitted, ok := FitPrompt(parts, 512)
	if !ok {
		t.Fatal("a shortened excerpt should fit")
	}
	if !fitted.ShortenedDocs {
		t.Fatal("documentation should have been shortened")
	}
	if strings.Contains(fitted.Parts.Documentation, "Guide utilisateur — Suite") {
		t.Fatal("the second section should have been dropped")
	}
}

// TestFitPromptLeavesAShortPrompt checks that a prompt already inside the budget
// is left unchanged.
func TestFitPromptLeavesAShortPrompt(t *testing.T) {
	parts := PromptParts{Community: "abcd1234", UserMsg: "bonjour"}
	fitted, ok := FitPrompt(parts, 4096)
	if !ok || fitted.DroppedHistory || fitted.ShortenedDocs {
		t.Fatalf("short prompt changed: %+v", fitted)
	}
}

// TestFitPromptUnknownWindowKeepsThePrompt checks that an unloaded model
// does not invent a window before Ollama has allocated one.
func TestFitPromptUnknownWindowKeepsThePrompt(t *testing.T) {
	parts := PromptParts{
		Community: "abcd1234",
		History:   []string{"User: ancien"},
		UserMsg:   "suite",
	}
	fitted, ok := FitPrompt(parts, 0)
	if !ok || fitted.DroppedHistory || len(fitted.Parts.History) != 1 {
		t.Fatalf("unknown window: %+v ok=%t", fitted, ok)
	}
}

// TestContextNoticeNamesTheReduction checks the member-facing warnings.
func TestContextNoticeNamesTheReduction(t *testing.T) {
	got := ContextNotice(CompactResult{DroppedHistory: true, ShortenedDocs: true}, true, false)
	for _, want := range []string{"tours les plus anciens", "documentation plus court", "réponse a été coupée"} {
		if !strings.Contains(got, want) {
			t.Fatalf("notice %q missing %q", got, want)
		}
	}
	if !strings.Contains(ContextNotice(CompactResult{}, false, true), "/clear") {
		t.Fatal("a prompt that cannot fit should mention /clear")
	}
}

// TestGenerationCutReadsTheWindow checks the two signs that a reply hit the window.
func TestGenerationCutReadsTheWindow(t *testing.T) {
	if !(Generation{DoneReason: "limit"}).Cut(0) {
		t.Fatal("limit should count as a cut")
	}
	if !(Generation{PromptTokens: 3000, ReplyTokens: 1096}).Cut(4096) {
		t.Fatal("a full window should count as a cut")
	}
	if (Generation{DoneReason: "stop", PromptTokens: 20, ReplyTokens: 10}).Cut(4096) {
		t.Fatal("a finished reply should not count as a cut")
	}
}
