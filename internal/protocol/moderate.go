package protocol

import (
	"crypto/sha256"
	"encoding/hex"
)

// ModeratePayload is the exact byte string signed for POST /v1/moderate-text.
// It is the word "moderate", a newline, and the hex SHA-256 of the text.
// The text stays in the request body so the model can read it, and out of the signature
// so a log of the signed payload cannot repeat the message.
func ModeratePayload(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "moderate\n" + hex.EncodeToString(sum[:])
}

// ModeratePurposePayload binds a review request to posting or report moderation.
func ModeratePurposePayload(text, purpose string) string {
	h := sha256.Sum256([]byte(text))
	return "moderate|" + purpose + "|" + hex.EncodeToString(h[:])
}
