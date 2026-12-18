package templates

import (
	"crypto/sha256"
	"encoding/hex"
)

// ID is the stored identity of one theme page.
// It is the first 16 hex characters of SHA-256(name + html). The name is
// already capitalized. The same page keeps the same id.
func ID(name, html string) string {
	sum := sha256.Sum256([]byte(name + html))
	return hex.EncodeToString(sum[:])[:16]
}
