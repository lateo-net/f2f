package protocol

import (
	"strings"
	"unicode/utf8"
)

// CleanNickname accepts a display name of at most 32 runes.
// A blank value clears the name. Control characters and the presence field
// delimiter are refused so two different presence requests cannot share a
// signed byte string.
func CleanNickname(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	if utf8.RuneCountInString(s) > 32 {
		return "", false
	}
	for _, r := range s {
		if r < 32 || r == 127 || r == '|' {
			return "", false
		}
	}
	return s, true
}

// ValidPresenceEndpoint reports whether endpoint is safe to include in the
// delimiter-separated presence signature. Host:port validation is a separate
// port-range policy; this check only rejects delimiters and control characters.
func ValidPresenceEndpoint(endpoint string) bool {
	for _, r := range endpoint {
		if r < 32 || r == 127 || r == '|' {
			return false
		}
	}
	return true
}

// PresenceBody is the exact byte string covered by a presence signature.
// The private and public endpoints are separate signed fields. The public
// endpoint may be empty when the client has no port-forwarding address.
func PresenceBody(privateEndpoint, publicEndpoint, pubB64, name string) []byte {
	body := privateEndpoint + "|" + publicEndpoint + "|" + pubB64
	if name != "" {
		body += "|" + name
	}
	return []byte(body)
}
