package main

import (
	"strings"
	"testing"
)

// TestMainPanelsKeepThemeColor checks that the home page softens panel fills
// without replacing the color an appearance already painted.
func TestMainPanelsKeepThemeColor(t *testing.T) {
	if !strings.Contains(homePage, "function softenMainPanels") || !strings.Contains(homePage, "var alpha = 0.75;") {
		t.Fatal("main panels should keep the theme color with a little transparency")
	}
	if !strings.Contains(homePage, "#cmd-pop") || !strings.Contains(homePage, "composer, .preview, #cmd-pop") {
		t.Fatal("slash-command list should use the same panel transparency")
	}
	if !strings.Contains(homePage, "cmdPop.style.maxHeight") || !strings.Contains(homePage, "cmdPop.style.overflowY = 'auto'") {
		t.Fatal("slash-command list should stay inside the window and scroll")
	}
	if !strings.Contains(homePage, "softenMainPanels();") {
		t.Fatal("main panels should be softened after the page paints")
	}
	if strings.Contains(homePage, "section.card { background: rgba") || strings.Contains(homePage, "section.card, details.dropdown { background:") {
		t.Fatal("a page rule must not replace the theme card color")
	}
}
