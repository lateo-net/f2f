package protocol

import (
	"strings"
	"unicode/utf8"
)

// CleanNickname accepts a display name of at most 32 runes.
// A blank value clears the name. Control characters are refused.
func CleanNickname(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	if utf8.RuneCountInString(s) > 32 {
		return "", false
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			return "", false
		}
	}
	return s, true
}

// PresenceBody is the exact byte string covered by a presence signature.
// An empty nickname keeps the historical endpoint|publicKey form so an older
// server still accepts a client that has not chosen a name.
func PresenceBody(endpoint, pubB64, name string) []byte {
	if name == "" {
		return []byte(endpoint + "|" + pubB64)
	}
	return []byte(endpoint + "|" + pubB64 + "|" + name)
}
