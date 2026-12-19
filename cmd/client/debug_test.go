package main

import (
	"strings"
	"testing"
)

// TestResponseSummaryBoundsAndSanitizes checks that HTTP error excerpts stay short and single-line.
func TestResponseSummaryBoundsAndSanitizes(t *testing.T) {
	if got := responseSummary([]byte(" rate\nlimit\t ")); got != "rate limit" {
		t.Fatalf("summary = %q", got)
	}
	got := responseSummary([]byte(strings.Repeat("x", 300)))
	if len([]rune(got)) != 259 || !strings.HasSuffix(got, "...") {
		t.Fatalf("long summary length/suffix = %d / %q", len([]rune(got)), got[len(got)-3:])
	}
}
