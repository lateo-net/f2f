package protocol

import (
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"time"
)

// CommunityKey is the key pair derived from a community secret.
// PublicKey may be sent to the server; PrivateKey must remain on the client.
type CommunityKey struct {
	PublicKey  ed25519.PublicKey  `json:"-"`
	PrivateKey ed25519.PrivateKey `json:"-"`
}

// DeriveCommunityKey derives a community key pair without revealing the secret.
// The community ID binds the key to the name+secret derivation already used by f2f.
func DeriveCommunityKey(communityID, secret string) (*CommunityKey, error) {
	if !ValidCommunityID(communityID) {
		return nil, fmt.Errorf("invalid community id")
	}
	if secret == "" {
		return nil, fmt.Errorf("community secret is required")
	}
	seed := sha256.Sum256([]byte("f2f-community-key-v1\x00" + communityID + "\x00" + secret))
	privateKey := ed25519.NewKeyFromSeed(seed[:])
	publicKey, ok := privateKey.Public().(ed25519.PublicKey)
	if !ok || len(publicKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("cannot derive community public key")
	}
	return &CommunityKey{PublicKey: publicKey, PrivateKey: privateKey}, nil
}

// communitySignatureMessage domain-separates community proofs from peer signatures.
func communitySignatureMessage(communityID, peerID string, ts int64, payload []byte) []byte {
	msg := []byte("f2f-community-v1|")
	return append(msg, signatureMessage(communityID, peerID, ts, payload)...)
}

// Sign signs a community proof with the derived private key.
func (k *CommunityKey) Sign(communityID, peerID string, ts int64, payload []byte) []byte {
	if k == nil || len(k.PrivateKey) != ed25519.PrivateKeySize {
		return nil
	}
	return ed25519.Sign(k.PrivateKey, communitySignatureMessage(communityID, peerID, ts, payload))
}

// VerifyCommunity verifies a fresh community proof and its length constraints.
func VerifyCommunity(pub ed25519.PublicKey, communityID, peerID string, ts int64, payload, sig []byte) bool {
	if len(pub) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return false
	}
	if !ValidCommunityID(communityID) || !ValidPeerIDHash(peerID) {
		return false
	}
	if time.Now().Unix()-ts > 300 || ts-time.Now().Unix() > 60 {
		return false
	}
	msg := communitySignatureMessage(communityID, peerID, ts, payload)
	return ed25519.Verify(pub, msg, sig)
}
