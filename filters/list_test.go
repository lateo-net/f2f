package filters

import (
	"strings"
	"testing"
)

// TestMaskKeepsOrdinaryWords checks whole words, phrases, accents, and image markers.
func TestMaskKeepsOrdinaryWords(t *testing.T) {
	list := Parse([]byte("# commentaire\n\nconnard\nENCULÉ\nta gueule\ncasse couilles\n"))
	if got := list.apply("la connaissance du connard"); got != "la connaissance du ***" {
		t.Fatalf("whole word: %q", got)
	}
	if got := list.apply("Quel ENCULÉ."); got != "Quel ***." {
		t.Fatalf("accent: %q", got)
	}
	if got := list.apply("ta gueule !"); got != "*** !" {
		t.Fatalf("phrase: %q", got)
	}
	if got := list.apply("casse-couilles"); got != "***" {
		t.Fatalf("hyphen: %q", got)
	}
	marker := "[[img:connard]]"
	if got := list.apply("salut " + marker + " connard"); got != "salut "+marker+" ***" {
		t.Fatalf("marker: %q", got)
	}
	if got := list.apply("qu'on sache"); strings.Contains(got, "***") {
		t.Fatalf("apostrophe: %q", got)
	}
}

// TestMaskFollowsTheInterfaceLanguage checks that each locale uses only its own file.
func TestMaskFollowsTheInterfaceLanguage(t *testing.T) {
	if got := Mask("fr_FR", "un connard ici"); got != "un *** ici" {
		t.Fatalf("french: %q", got)
	}
	if got := Mask("fr_FR", "what the fuck"); got != "what the fuck" {
		t.Fatalf("french must keep english: %q", got)
	}
	if strings.Contains(Mask("fr_FR", "la connaissance"), "***") {
		t.Fatal("connaissance was masked")
	}
	if Mask("fr_FR", "nique ta mère") != "***" {
		t.Fatalf("phrase: %q", Mask("fr_FR", "nique ta mère"))
	}
	if got := Mask("en_US", "what the fuck"); got != "what the ***" {
		t.Fatalf("english: %q", got)
	}
	if got := Mask("en_US", "un connard ici"); got != "un connard ici" {
		t.Fatalf("english must keep french: %q", got)
	}
	if strings.Contains(Mask("en_US", "the class photo"), "***") {
		t.Fatal("class was masked")
	}
	if got := Mask("", "un connard ici"); got != "un *** ici" {
		t.Fatalf("empty locale: %q", got)
	}
}
