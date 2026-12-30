package session

import (
	"bytes"
	"testing"
)

// TestVoiceSignalRoundTrip verifies authenticated encryption and decryption.
func TestVoiceSignalRoundTrip(t *testing.T) {
	secret := "a test community secret with enough entropy"
	communityID := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	aad := []byte("community|sender|recipient|pm|call")
	plaintext := []byte(`{"type":"offer","sdp":"v=0"}`)
	ciphertext, err := EncryptVoiceSignal(secret, communityID, aad, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ciphertext, plaintext) {
		t.Fatal("plaintext appears in ciphertext")
	}
	decrypted, err := DecryptVoiceSignal(secret, communityID, aad, ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decrypted, plaintext) {
		t.Fatalf("decrypted %q, want %q", decrypted, plaintext)
	}
}

// TestVoiceSignalRejectsWrongContext checks key and AAD separation.
func TestVoiceSignalRejectsWrongContext(t *testing.T) {
	secret := "secret"
	communityID := "community"
	aad := []byte("right-context")
	ciphertext, err := EncryptVoiceSignal(secret, communityID, aad, []byte("payload"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptVoiceSignal(secret, communityID, []byte("wrong-context"), ciphertext); err == nil {
		t.Fatal("wrong AAD accepted")
	}
	if _, err := DecryptVoiceSignal("wrong-secret", communityID, aad, ciphertext); err == nil {
		t.Fatal("wrong key accepted")
	}
	if _, err := DecryptVoiceSignal(secret, communityID, aad, ciphertext[:4]); err == nil {
		t.Fatal("truncated ciphertext accepted")
	}
}

// TestVoiceSignalUsesFreshNonces checks that equal plaintexts differ.
func TestVoiceSignalUsesFreshNonces(t *testing.T) {
	first, err := EncryptVoiceSignal("secret", "community", []byte("aad"), []byte("same"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := EncryptVoiceSignal("secret", "community", []byte("aad"), []byte("same"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) {
		t.Fatal("two encryptions reused a nonce or ciphertext")
	}
}
