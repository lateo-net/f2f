package client

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"

	"f2f/internal/protocol"
	"f2f/internal/session"
)

// RelayMessage sends a chat/wall/PM via the server when direct P2P is impossible.
// File transfers are not allowed through this path.
func RelayMessage(serverURL, communityID, secret, to, payload string, id *protocol.PeerIdentity) error {
	if id == nil {
		return fmt.Errorf("missing identity")
	}
	ciphertext, err := session.EncryptRelay(secret, communityID, []byte(payload))
	if err != nil {
		return err
	}
	payload = base64.StdEncoding.EncodeToString(ciphertext)
	// Bind the routing recipient as well as the ciphertext. Otherwise a valid
	// signed request can be retargeted to another present peer.
	st := SignStamp(communityID, to+"|"+payload, id)

	body := map[string]any{
		"community_id": communityID,
		"from":         id.ID,
		"to":           to,
		"payload":      payload,
		"timestamp":    st.Timestamp,
		"signature":    st.Signature,
		"public_key":   st.PublicKey,
	}
	b, _ := json.Marshal(body)
	resp, err := PostJSON(serverURL+"/v1/relay", b)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("relay failed: %s", resp.Status)
	}
	return nil
}
