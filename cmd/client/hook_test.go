package main

import (
	"strings"
	"testing"
)

// TestWorkflowWallText checks the wall marker is added once.
func TestWorkflowWallText(t *testing.T) {
	if got := workflowWallText("  Échec du build  "); got != "⚙ Échec du build" {
		t.Fatalf("prefix: %q", got)
	}
	if got := workflowWallText("⚙ déjà"); got != "⚙ déjà" {
		t.Fatalf("twice: %q", got)
	}
	if workflowWallText("  ") != "" {
		t.Fatal("blank should stay blank")
	}
	for _, part := range []string{`data-hook="on"`, `data-hook="off"`, `data-hook="rotate"`, `'/hook'`, `id="form-mod-policy"`, `id="mod-prompt"`, `id="mod-policy-off"`, `function wallLine`, `data-wall-lock`, `data-word-filter`, `form-wall').hidden = none || locked`, `data-section="moderation"`, `function botLLM`, `class="llm`} {
		if !strings.Contains(homePage, part) {
			t.Fatalf("missing %s", part)
		}
	}
}
