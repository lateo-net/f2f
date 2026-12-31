package protocol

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
