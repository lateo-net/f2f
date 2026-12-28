package markdown

import (
	"strings"
	"testing"
)

// TestTableEscapesCells checks that values stay inside their Markdown column.
func TestTableEscapesCells(t *testing.T) {
	got := Table(
		[]string{"Indicateur", "Valeur"},
		[][]string{{"CPU", "ok (50 %)"}, {"GPU", "a|b\non deux lignes"}},
	)
	for _, want := range []string{
		"| Indicateur | Valeur |",
		"| --- | --- |",
		"| CPU | ok (50 %) |",
		`| GPU | a\|b on deux lignes |`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "a|b\non deux lignes") {
		t.Fatalf("a cell introduced another row or column: %q", got)
	}
}

// TestTablePadsShortRows checks that a partial reading still has a rectangular table.
func TestTablePadsShortRows(t *testing.T) {
	got := Table([]string{"A", "B", "C"}, [][]string{{"one"}})
	if !strings.Contains(got, "| one |  |  |") {
		t.Fatalf("short row was not padded: %q", got)
	}
}
