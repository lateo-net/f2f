package client

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"f2f/internal/protocol"
)

// Moderate asks the server to kick or ban a peer. Only the community creator can succeed.
func Moderate(serverURL, communityID, action, target string, id *protocol.PeerIdentity) error {
	ts := time.Now().Unix()
	pubB64 := base64.StdEncoding.EncodeToString(id.PublicKey)
	payload := []byte(action + "|" + target)
	sig := id.Sign(communityID, id.ID, ts, payload)

	body := map[string]any{
		"community_id": communityID,
		"peer_id":      id.ID,
		"target":       target,
		"action":       action,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   pubB64,
	}
	b, _ := json.Marshal(body)
	resp, err := http.Post(serverURL+"/v1/mod", "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("mod failed: %s", resp.Status)
	}
	return nil
}

// GetRole returns "creator" or "member" for the current peer in a community.
func GetRole(serverURL, communityID string, id *protocol.PeerIdentity) (string, error) {
	u := fmt.Sprintf("%s/v1/role?community_id=%s&peer_id=%s", serverURL, communityID, id.ID)
	resp, err := http.Get(u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		Role string `json:"role"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	if out.Role == "" {
		out.Role = "member"
	}
	return out.Role, nil
}
