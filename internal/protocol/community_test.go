package protocol

import (
	"strings"
	"testing"
	"time"
)

// TestDerivedCommunityKeyProof checks that the public key verifies a proof
// without the private key or the original secret being needed by the verifier.
func TestDerivedCommunityKeyProof(t *testing.T) {
	communityID := strings.Repeat("a", 64)
	peerID := strings.Repeat("b", 64)
	key, err := DeriveCommunityKey(communityID, "a-test-secret-with-letters-123")
	if err != nil {
		t.Fatalf("DeriveCommunityKey returned an error: %v", err)
	}
	ts := time.Now().Unix()
	payload := []byte("role")
	sig := key.Sign(communityID, peerID, ts, payload)
	if !VerifyCommunity(key.PublicKey, communityID, peerID, ts, payload, sig) {
		t.Fatal("valid derived-community proof was rejected")
	}
	if VerifyCommunity(key.PublicKey, communityID, peerID, ts, []byte("other"), sig) {
		t.Fatal("proof was accepted for a different payload")
	}
}

func TestDerivedCommunityKeyRejectsMissingSecret(t *testing.T) {
	if _, err := DeriveCommunityKey(strings.Repeat("a", 64), ""); err == nil {
		t.Fatal("an empty community secret was accepted")
	}
}
