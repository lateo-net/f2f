package client

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"f2f/internal/protocol"
)

type BotRequest struct {
	CommunityID string `json:"community_id"`
	PeerID      string `json:"peer_id"`
	Message     string `json:"message"`
	Language    string `json:"language,omitempty"`
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
	PublicKey   string `json:"public_key"`
}

// AskBot sends a message to the permanent server-side assistant and returns its reply.
// language is display-only (fr_FR or en_US) and is not covered by the signature.
func AskBot(serverURL, communityID, message, language string, id *protocol.PeerIdentity) (string, error) {
	ts := time.Now().Unix()
	pubB64 := base64.StdEncoding.EncodeToString(id.PublicKey)
	sig := id.Sign(communityID, id.ID, ts, []byte(message))

	body := BotRequest{
		CommunityID: communityID,
		PeerID:      id.ID,
		Message:     message,
		Language:    language,
		Timestamp:   ts,
		Signature:   base64.StdEncoding.EncodeToString(sig),
		PublicKey:   pubB64,
	}
	b, _ := json.Marshal(body)

	resp, err := http.Post(serverURL+"/v1/bot", "application/json", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("bot error: %s %s", resp.Status, respBody)
	}
	var out struct {
		Reply string `json:"reply"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return "", err
	}
	return out.Reply, nil
}
