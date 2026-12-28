package main

import (
	"strings"
	"testing"

	"f2f/internal/i18n"
)

// TestTooltipsStayReadable checks that help text is a floating bubble.
// An absolute ::after is clipped by the chat panel and by the window edge.
func TestTooltipsStayReadable(t *testing.T) {
	if strings.Contains(homePage, "button.info::after") {
		t.Fatal("info tooltips still use a clipped ::after")
	}
	if !strings.Contains(homePage, "#tip { position: fixed;") {
		t.Fatal("tooltip is not fixed to the window")
	}
	if !strings.Contains(homePage, "overflow-wrap: break-word") || !strings.Contains(homePage, "white-space: pre-wrap") {
		t.Fatal("tooltip text does not wrap")
	}
	if !strings.Contains(homePage, "function placeTip(") {
		t.Fatal("tooltip placement is missing")
	}
	if strings.Contains(homePage, "el.title = v") {
		t.Fatal("native title still duplicates the tooltip")
	}
	for _, lang := range []string{"fr_FR", "en_US"} {
		for _, key := range []string{"image_help", "shared_help", "reindex_help", "wall_compose_help", "download_help"} {
			if !strings.Contains(i18n.T(lang, key), "\n") {
				t.Fatalf("%s %s has no line break", lang, key)
			}
		}
	}
}
