package protocol

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestSanitizeProfileTextTruncatesAndFlags checks receiving-side sanitization,
// rune-safe limits, line limits, and the conformance result.
func TestSanitizeProfileTextTruncatesAndFlags(t *testing.T) {
	name, conforming := SanitizeNickname("  " + strings.Repeat("é", MaxNicknameRunes+1) + "  ")
	if conforming {
		t.Fatal("an overlong nickname was marked conforming")
	}
	if got := utf8.RuneCountInString(name); got != MaxNicknameRunes {
		t.Fatalf("nickname has %d runes, want %d", got, MaxNicknameRunes)
	}
	if !utf8.ValidString(name) {
		t.Fatal("truncation split a UTF-8 encoding")
	}
	if got, ok := SanitizeNickname("Ada"); !ok || got != "Ada" {
		t.Fatalf("valid nickname = %q, %v", got, ok)
	}
	if _, ok := CleanNickname("\nAda"); ok {
		t.Fatal("a control character at the edge was accepted")
	}
	if got, ok := SanitizeNickname("👨\u200d👩\u200d👧\u200d👦"); !ok || got != "👨\u200d👩\u200d👧\u200d👦" {
		t.Fatalf("emoji joiners were not preserved: %q, %v", got, ok)
	}
	if got, ok := SanitizeNickname("li\x00gne|autre"); ok || got != "ligneautre" {
		t.Fatalf("unsafe nickname = %q, %v", got, ok)
	}

	description, conforming := SanitizeProfileDescription("une\ndeux\ntroix")
	if conforming || description != "une\ndeux" {
		t.Fatalf("three-line description = %q, %v", description, conforming)
	}
	description, conforming = SanitizeProfileDescription(strings.Repeat("a", MaxProfileDescriptionRunes+8))
	if conforming || utf8.RuneCountInString(description) != MaxProfileDescriptionRunes {
		t.Fatalf("long description = %q, %v", description, conforming)
	}
	if got, ok := SanitizeProfileDescription("\n\nune\ndeux\ntroix"); ok || got != "une\ndeux" {
		t.Fatalf("leading blank lines hid non-conformance: %q, %v", got, ok)
	}
	if got, ok := SanitizeProfileDescription("une\ndeux"); !ok || got != "une\ndeux" {
		t.Fatalf("valid description = %q, %v", got, ok)
	}
	if got, ok := SanitizeProfileDescription("interdit\x00"); ok || got != "interdit" {
		t.Fatalf("unsafe description = %q, %v", got, ok)
	}
}

// TestPresenceNicknameTransportBound checks the independent transport ceiling
// and the rejection of ambiguous presence names.
func TestPresenceNicknameTransportBound(t *testing.T) {
	if !ValidPresenceNickname(strings.Repeat("a", MaxPresenceNicknameRunes)) {
		t.Fatal("transport boundary was refused")
	}
	if ValidPresenceNickname(strings.Repeat("a", MaxPresenceNicknameRunes+1)) {
		t.Fatal("overlong presence name was accepted")
	}
	if ValidPresenceNickname("nom|autre") {
		t.Fatal("ambiguous presence name was accepted")
	}
}

// TestCleanProfileDescriptionEnforcesBothLimits checks local validation of the
// total rune count, including newlines, and the two-line ceiling.
func TestCleanProfileDescriptionEnforcesBothLimits(t *testing.T) {
	if got, ok := CleanProfileDescription("une\ndeux"); !ok || got != "une\ndeux" {
		t.Fatalf("two lines rejected: %q, %v", got, ok)
	}
	if _, ok := CleanProfileDescription("une\ndeux\ntroix"); ok {
		t.Fatal("three lines were accepted")
	}
	if _, ok := CleanProfileDescription("\n\nune"); ok {
		t.Fatal("blank leading lines hid the line limit")
	}
	if _, ok := CleanProfileDescription(strings.Repeat("a", MaxProfileDescriptionRunes+1)); ok {
		t.Fatal("33 runes were accepted")
	}
	if got, ok := CleanProfileDescription(strings.Repeat("a", MaxProfileDescriptionRunes-2) + "\nb"); !ok || got != strings.Repeat("a", MaxProfileDescriptionRunes-2)+"\nb" {
		t.Fatal("32 runes including the newline should be accepted")
	}
	if _, ok := CleanProfileDescription(strings.Repeat("a", MaxProfileDescriptionRunes-1) + "\nb"); ok {
		t.Fatal("33 runes including the newline should be refused")
	}
}
