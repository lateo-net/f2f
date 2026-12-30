package session

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
)

const voiceSignalNonceSize = 12

// DeriveVoiceSignalKey derives a key separate from relay and P2P session keys.
// The community identifier is included so the same secret cannot be reused
// accidentally in another community.
func DeriveVoiceSignalKey(secret, communityID string) []byte {
	ikm := []byte(secret + "\x00" + communityID)
	prk := hkdfExtract([]byte("f2f-voice-signal-v1"), ikm)
	return hkdfExpand32(prk, "f2f-voice-signal-key-v1")
}

// newVoiceAEAD constructs the AEAD used only for voice signaling.
func newVoiceAEAD(secret, communityID string) (cipher.AEAD, error) {
	if secret == "" || communityID == "" {
		return nil, fmt.Errorf("voice signaling key material is missing")
	}
	block, err := aes.NewCipher(DeriveVoiceSignalKey(secret, communityID))
	if err != nil {
		return nil, fmt.Errorf("voice signaling cipher: %w", err)
	}
	return cipher.NewGCM(block)
}

// EncryptVoiceSignal encrypts one signaling message. The returned value is the
// random nonce followed by the AES-GCM ciphertext and authentication tag.
func EncryptVoiceSignal(secret, communityID string, aad, plaintext []byte) ([]byte, error) {
	aead, err := newVoiceAEAD(secret, communityID)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, voiceSignalNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("voice signaling nonce: %w", err)
	}
	return aead.Seal(nonce, nonce, plaintext, aad), nil
}

// DecryptVoiceSignal authenticates and decrypts one voice signaling message.
// The AAD must exactly match the routing context used for encryption.
func DecryptVoiceSignal(secret, communityID string, aad, ciphertext []byte) ([]byte, error) {
	aead, err := newVoiceAEAD(secret, communityID)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < voiceSignalNonceSize+aead.Overhead() {
		return nil, fmt.Errorf("voice signaling ciphertext is truncated")
	}
	nonce := ciphertext[:voiceSignalNonceSize]
	body := ciphertext[voiceSignalNonceSize:]
	plaintext, err := aead.Open(nil, nonce, body, aad)
	if err != nil {
		return nil, fmt.Errorf("voice signaling authentication failed: %w", err)
	}
	return plaintext, nil
}
