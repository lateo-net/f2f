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
	Profile     string `json:"profile,omitempty"` // default or admin-configured expert
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
	PublicKey   string `json:"public_key"`
}

// AskBot sends a message to the permanent server-side assistant and returns its reply.
// language is display-only (fr_FR or en_US) and is not covered by the signature.
func AskBot(serverURL, communityID, message, language string, id *protocol.PeerIdentity) (string, error) {
	return AskBotProfile(serverURL, communityID, message, language, "default", id)
}

// AskBotProfile requests the default model or the server's preconfigured expert model.
func AskBotProfile(serverURL, communityID, message, language, profile string, id *protocol.PeerIdentity) (string, error) {
	return postBot(serverURL, communityID, message, language, profile, id, 0)
}

// DropBotMemory asks the server to forget this peer's recent assistant turns.
// Those turns are the context the next model call would see.
// It tries twice. Each try gives up after two seconds, so a dead server cannot hold the clear.
func DropBotMemory(serverURL, communityID, language string, id *protocol.PeerIdentity) error {
	var err error
	for try := 0; try < 2; try++ {
		_, err = postBot(serverURL, communityID, "/clear", language, "default", id, 2*time.Second)
		if err == nil {
			return nil
		}
	}
	return err
}

// postBot signs one assistant request. A positive timeout bounds a dead server.
// Zero uses the default client, which waits until the connection ends.
func postBot(serverURL, communityID, message, language, profile string, id *protocol.PeerIdentity, timeout time.Duration) (string, error) {
	ts := time.Now().Unix()
	pubB64 := base64.StdEncoding.EncodeToString(id.PublicKey)
	sig := id.Sign(communityID, id.ID, ts, []byte(message))

	body := BotRequest{
		CommunityID: communityID,
		PeerID:      id.ID,
		Message:     message,
		Language:    language,
		Profile:     profile,
		Timestamp:   ts,
		Signature:   base64.StdEncoding.EncodeToString(sig),
		PublicKey:   pubB64,
	}
	b, _ := json.Marshal(body)

	httpClient := http.DefaultClient
	if timeout > 0 {
		httpClient = &http.Client{Timeout: timeout}
	}
	resp, err := httpClient.Post(serverURL+"/v1/bot", "application/json", bytes.NewReader(b))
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
