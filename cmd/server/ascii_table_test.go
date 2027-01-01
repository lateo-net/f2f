//go:build linux

package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestASCIITableAlignsAndWraps checks borders, padding, and wrapped cells.
func TestASCIITableAlignsAndWraps(t *testing.T) {
	table := asciiTableWidth(
		[]string{"Paramètre", "Valeur"},
		[][]string{
			{"listen", ":8080"},
			{"terms", "Reste respectueux et tolérant dans cette communauté."},
		},
		40,
	)
	if strings.Contains(table, "| --- |") {
		t.Fatalf("markdown table: %s", table)
	}
	lines := strings.Split(table, "\n")
	if len(lines) < 6 || !strings.HasPrefix(lines[0], "+") || !strings.HasSuffix(lines[0], "+") {
		t.Fatalf("borders: %q", table)
	}
	width := utf8.RuneCountInString(lines[0])
	for _, line := range lines {
		if utf8.RuneCountInString(line) != width {
			t.Fatalf("ragged line %q in %s", line, table)
		}
	}
	if !strings.Contains(table, "| listen") || !strings.Contains(table, ":8080") {
		t.Fatalf("short row missing: %s", table)
	}
	if !strings.Contains(table, "Reste respectueux") || !strings.Contains(table, "communauté.") {
		t.Fatalf("wrapped value missing: %s", table)
	}
	if strings.Contains(table, "Paramètr\n") || strings.Contains(table, "| Paramètr ") {
		t.Fatalf("header was wrapped: %s", table)
	}
}
