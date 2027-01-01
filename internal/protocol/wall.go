package protocol

import (
	"crypto/sha256"
	"encoding/hex"
)

// WallAppendPayload is the signed string for one new wall record.
// prev is the previous record hash, or empty for the first record.
// bodyB64 is the standard base64 of the ciphertext, so the signature
// covers the exact bytes the server stores.
func WallAppendPayload(prev, kind, bodyB64 string) []byte {
	return []byte("wall|" + prev + "|" + kind + "|" + bodyB64)
}

// WallDropPayload is the signed string for hiding one record.
// Hiding does not append a record and does not move the chain tip.
func WallDropPayload(hash string) []byte {
	return []byte("wall-drop|" + hash)
}

// BotReportPayload is the member signature for asking the server to append
// one wall report under the bot identity. The ticket is the one-time proof
// that this member's post was just judged at the warn level. The stored
// record itself is signed by the bot, not by this payload.
func BotReportPayload(prev, bodyB64, ticket string) []byte {
	return []byte("bot-report|" + prev + "|" + bodyB64 + "|" + ticket)
}

// WallRecordHash is the chain identity of one opaque record.
// A zero byte separates the fields so a value cannot slide into the next one.
// The server recomputes this; it does not trust a hash sent by the client.
func WallRecordHash(communityID, peerID, prev, kind string, body []byte) string {
	h := sha256.New()
	for _, part := range []string{communityID, peerID, prev, kind} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}
