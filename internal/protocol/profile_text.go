package protocol

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxNicknameRunes is the largest pseudonym accepted by the local settings.
	MaxNicknameRunes = 16
	// MaxProfileDescriptionRunes is the largest description shared in a PROFILE frame.
	// Newline characters count toward this total, as they are characters too.
	MaxProfileDescriptionRunes = 32
	// MaxProfileDescriptionLines is the largest number of description lines.
	MaxProfileDescriptionLines = 2
	// MaxPresenceNicknameRunes bounds a name transported in presence metadata.
	// It is deliberately larger than the display limit so receiving clients can
	// truncate and warn instead of making older peers disappear.
	MaxPresenceNicknameRunes = 256
)

// unsafeProfileRune reports control and bidi/format characters that can make a
// profile misleading. ZWJ and ZWNJ stay allowed because emoji and several
// writing systems need them; other format characters are removed.
func unsafeProfileRune(r rune) bool {
	if unicode.IsControl(r) {
		return true
	}
	if !unicode.Is(unicode.Cf, r) {
		return false
	}
	return r != '\u200c' && r != '\u200d'
}

// CleanNickname accepts a display name of at most MaxNicknameRunes runes.
// A blank value clears the name. Control characters, unsafe format characters
// and the presence field delimiter are refused so two presence requests cannot
// share a signed byte string. Surrounding whitespace is normalized.
func CleanNickname(s string) (string, bool) {
	if !utf8.ValidString(s) || strings.Contains(s, "|") {
		return "", false
	}
	for _, r := range s {
		if unsafeProfileRune(r) {
			return "", false
		}
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	if utf8.RuneCountInString(s) > MaxNicknameRunes {
		return "", false
	}
	return s, true
}

// ValidPresenceNickname checks only the transport safety of a presence name.
// Display limits deliberately do not belong here: an older or hostile client
// can send a long name, and each receiving client must truncate it and warn the
// user. The delimiter is still refused because it would make the signed
// presence payload ambiguous, and the transport bound limits event amplification.
// Control characters are left for receiving clients to remove; JSON and the
// server's Markdown table encoder keep their output safe.
func ValidPresenceNickname(s string) bool {
	return utf8.ValidString(s) && !strings.Contains(s, "|") && utf8.RuneCountInString(s) <= MaxPresenceNicknameRunes
}

// CleanProfileDescription normalizes and validates a local profile description.
// CRLF and CR are normalized to LF, surrounding whitespace is trimmed, and at
// most MaxProfileDescriptionLines lines and MaxProfileDescriptionRunes runes
// are accepted. Tabs and newlines are allowed; other unsafe control or format
// characters are refused, while emoji joiners remain valid. The line count is
// checked before surrounding whitespace is trimmed.
func CleanProfileDescription(s string) (string, bool) {
	s = normalizeDescriptionNewlines(s)
	if !utf8.ValidString(s) {
		return "", false
	}
	for _, r := range s {
		if r == '\n' || r == '\t' {
			continue
		}
		if unsafeProfileRune(r) {
			return "", false
		}
	}
	lineNonconforming := strings.Count(s, "\n") >= MaxProfileDescriptionLines
	s = strings.TrimSpace(s)
	if len([]rune(s)) > MaxProfileDescriptionRunes || lineNonconforming {
		return "", false
	}
	return s, true
}

// SanitizeNickname returns a safe display name and whether the received value
// was already conforming. It removes control/format characters and the
// presence delimiter, then truncates to MaxNicknameRunes runes. The boolean is
// false when any removal or truncation was necessary. Surrounding whitespace
// normalization is not hostile; invalid UTF-8 is flagged.
func SanitizeNickname(s string) (string, bool) {
	return sanitizeProfileText(s, MaxNicknameRunes, 1, false, true)
}

// SanitizeProfileDescription returns a safe display description and whether the
// received value was already conforming. It normalizes line endings, removes
// unsafe characters, keeps at most two lines, and truncates to 32 runes in total.
// The boolean is false when any removal or truncation was necessary.
func SanitizeProfileDescription(s string) (string, bool) {
	return sanitizeProfileText(s, MaxProfileDescriptionRunes, MaxProfileDescriptionLines, true, false)
}

// normalizeDescriptionNewlines makes all accepted description line endings
// identical before length and line-count checks.
func normalizeDescriptionNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// sanitizeProfileText is the shared receiving-side sanitizer. nickname selects
// the single-line presence delimiter rule; multiline selects description rules.
// The returned boolean reports conformance of the input, not the safety of the
// returned text.
func sanitizeProfileText(s string, maxRunes, maxLines int, multiline, nickname bool) (string, bool) {
	conforming := utf8.ValidString(s)
	if !conforming {
		s = strings.ToValidUTF8(s, "")
	}
	if multiline {
		s = normalizeDescriptionNewlines(s)
	}

	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if multiline && (r == '\n' || r == '\t') {
			b.WriteRune(r)
			continue
		}
		if (nickname && r == '|') || unsafeProfileRune(r) {
			conforming = false
			continue
		}
		b.WriteRune(r)
	}
	candidate := b.String()
	cleaned := strings.TrimSpace(candidate)
	lineNonconforming := multiline && strings.Count(candidate, "\n") >= maxLines
	if utf8.RuneCountInString(cleaned) > maxRunes || lineNonconforming || (multiline && strings.Count(cleaned, "\n") >= maxLines) {
		conforming = false
		cleaned = truncateProfileText(cleaned, maxRunes, maxLines, multiline)
	}
	return cleaned, conforming
}

// truncateProfileText keeps a rune-safe prefix within both profile limits.
// It never splits a UTF-8 encoding and never adds an ellipsis beyond the limit.
func truncateProfileText(s string, maxRunes, maxLines int, multiline bool) string {
	runes := []rune(s)
	if !multiline {
		if len(runes) > maxRunes {
			runes = runes[:maxRunes]
		}
		return string(runes)
	}
	var b strings.Builder
	count, lines := 0, 1
	for _, r := range runes {
		if count >= maxRunes {
			break
		}
		if r == '\n' {
			if lines >= maxLines {
				break
			}
			lines++
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}
