package client

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/session"
)

// RelayMessage sends a chat/wall/PM via the server when direct P2P is impossible.
// File transfers are not allowed through this path.
func RelayMessage(serverURL, communityID, secret, to, payload string, id *protocol.PeerIdentity) error {
	ciphertext, err := session.EncryptRelay(secret, communityID, []byte(payload))
	if err != nil {
		return err
	}
	payload = base64.StdEncoding.EncodeToString(ciphertext)
	ts := time.Now().Unix()
	pubB64 := base64.StdEncoding.EncodeToString(id.PublicKey)
	sig := id.Sign(communityID, id.ID, ts, []byte(payload))

	body := map[string]any{
		"community_id": communityID,
		"from":         id.ID,
		"to":           to,
		"payload":      payload,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   pubB64,
	}
	b, _ := json.Marshal(body)
	resp, err := http.Post(serverURL+"/v1/relay", "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("relay failed: %s", resp.Status)
	}
	return nil
}
