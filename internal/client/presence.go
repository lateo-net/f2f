package client

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/version"
)

type PresencePayload struct {
	CommunityID string `json:"community_id"`
	PeerID      string `json:"peer_id"`
	Endpoint    string `json:"endpoint"`
	PublicKey   string `json:"public_key"`
	Name        string `json:"name,omitempty"`
	Version     string `json:"version,omitempty"`
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
}

// SendPresence registers or heartbeats with the server for one community.
// name is the nickname covered by the signature when it is not empty.
// The returned version is the server's, and only when the presence was accepted.
func SendPresence(serverURL, communityID, endpoint, name string, id *protocol.PeerIdentity) (string, error) {
	ts := time.Now().Unix()
	pubB64 := base64.StdEncoding.EncodeToString(id.PublicKey)
	payload := protocol.PresenceBody(endpoint, pubB64, name)
	sig := id.Sign(communityID, id.ID, ts, payload)

	body := PresencePayload{
		CommunityID: communityID,
		PeerID:      id.ID,
		Endpoint:    endpoint,
		PublicKey:   pubB64,
		Name:        name,
		Version:     version.Current(),
		Timestamp:   ts,
		Signature:   base64.StdEncoding.EncodeToString(sig),
	}
	b, _ := json.Marshal(body)

	req, _ := http.NewRequest(http.MethodPost, serverURL+"/v1/presence", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := DoWithRetry(req, 3)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return "", fmt.Errorf("presence failed: %s", resp.Status)
	}
	return strings.TrimSpace(resp.Header.Get(version.Header)), nil
}
