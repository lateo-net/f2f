package client

import (
	"encoding/base64"
	"testing"

	"f2f/internal/protocol"
)

// TestVerifyPeerKeyBindsIDAndKey checks both sides of the identity binding.
func TestVerifyPeerKeyBindsIDAndKey(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pub := base64.StdEncoding.EncodeToString(id.PublicKey)
	if _, err := VerifyPeerKey(id.ID, pub); err != nil {
		t.Fatalf("matching identity rejected: %v", err)
	}
	if _, err := VerifyPeerKey(other.ID, pub); err == nil {
		t.Fatal("a valid key was accepted for another peer id")
	}
}
