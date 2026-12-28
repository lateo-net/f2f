package guides

import (
	"strings"
	"testing"
)

// TestMainEndpointsReadsTheProtocolTable checks that the command list
// comes from the protocol table, including a path that shares a row.
func TestMainEndpointsReadsTheProtocolTable(t *testing.T) {
	rows := MainEndpoints()
	if len(rows) < 8 {
		t.Fatalf("too few endpoints: %d", len(rows))
	}
	got := InfoAPIReply("/info api")
	for _, want := range []string{"/v1/presence", "/v1/bot", "/v1/info", "/v1/metrics", "Endpoints principaux"} {
		if !strings.Contains(got, want) {
			t.Fatalf("list missing %q in %q", want, got)
		}
	}
	if !strings.Contains(got, "| Méthode | Chemin | Fonction |") || !strings.Contains(got, "| --- | --- | --- |") {
		t.Fatal("the endpoints should be returned as a Markdown table")
	}
}

// TestInfoAPIReplyAsksForTheAPIWord checks the usage line.
func TestInfoAPIReplyAsksForTheAPIWord(t *testing.T) {
	if got := InfoAPIReply("/info api extra"); got != "Usage : /info api" {
		t.Fatalf("unknown argument: %q", got)
	}
	if !InfoAPICommand(" /INFO api ") || InfoAPICommand("/info") || InfoAPICommand("/info mem") || InfoAPICommand("/api list") {
		t.Fatal("info api command detection")
	}
}

// TestParseMainEndpointsStopsAtTheNextHeading checks that later protocol
// sections are not mixed into the main table.
func TestParseMainEndpointsStopsAtTheNextHeading(t *testing.T) {
	text := "## Endpoints principaux\n\n| Méthode | Chemin | Fonction |\n|---|---|---|\n| GET | `/v1/info` | public |\n\n## Suite\n\n| GET | `/v1/secret` | no |\n"
	rows := parseMainEndpoints(text)
	if len(rows) != 1 || rows[0].Path != "`/v1/info`" || rows[0].Role != "public" {
		t.Fatalf("rows: %+v", rows)
	}
}
