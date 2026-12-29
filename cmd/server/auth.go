//go:build linux

package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"

	"f2f/internal/protocol"
)

// decodeCappedJSON reads exactly one JSON value and rejects a body larger than
// max. A decoder limited to max bytes could otherwise accept a valid object
// followed by an unexamined suffix.
func decodeCappedJSON(r *http.Request, max int64, dst any) error {
	raw, tooBig, err := readBody(r.Body, max)
	if err != nil {
		return err
	}
	if tooBig {
		return errors.New("request body too large")
	}
	return json.Unmarshal(raw, dst)
}

// parsePeerKey decodes a base64 Ed25519 public key and signature.
func parsePeerKey(pubB64, sigB64 string) (ed25519.PublicKey, []byte, bool) {
	pubBytes, err := base64.StdEncoding.DecodeString(pubB64)
	sig, sigErr := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || sigErr != nil || len(pubBytes) != ed25519.PublicKeySize {
		return nil, nil, false
	}
	return ed25519.PublicKey(pubBytes), sig, true
}

// signedPeer reports a fresh signature whose claimed id is the hash of the key.
// Verify alone accepts any id the key signs over, so a caller could name someone else.
func signedPeer(pub ed25519.PublicKey, cid, peerID string, ts int64, payload, sig []byte) bool {
	return protocol.Verify(pub, cid, peerID, ts, payload, sig) && samePeer(pub, peerID)
}
