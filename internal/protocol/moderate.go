package protocol

import (
	"crypto/sha256"
	"encoding/hex"
)

// MaxModPromptRunes is the stored cap of one community text rule.
const MaxModPromptRunes = 2048

// ValidModLevel accepts the four text-policy levels.
func ValidModLevel(level string) bool {
	switch level {
	case "off", "warn", "censor", "ban":
		return true
	default:
		return false
	}
}

// ModRank orders moderation levels from off to ban.
func ModRank(level string) int {
	switch level {
	case "ban":
		return 3
	case "censor":
		return 2
	case "warn":
		return 1
	default:
		return 0
	}
}

// ModSignPayload binds the level and the prompt into the signed bytes.
// The level is a single token, so a newline can separate it from a prompt that itself contains newlines.
func ModSignPayload(level, prompt string) string {
	return level + "\n" + prompt
}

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
