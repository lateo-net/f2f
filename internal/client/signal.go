package client

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"f2f/internal/protocol"
)

type SignalPayload struct {
	CommunityID string `json:"community_id"`
	From        string `json:"from"`
	To          string `json:"to"`
	Payload     string `json:"payload"`
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
	PublicKey   string `json:"public_key"`
}

// SendSignal delivers an opaque payload to another peer via the server.
func SendSignal(serverURL, communityID, to, payload string, id *protocol.PeerIdentity) error {
	ts := time.Now().Unix()
	pubB64 := base64.StdEncoding.EncodeToString(id.PublicKey)
	sig := id.Sign(communityID, id.ID, ts, []byte(to+"|"+payload))

	body := SignalPayload{
		CommunityID: communityID,
		From:        id.ID,
		To:          to,
		Payload:     payload,
		Timestamp:   ts,
		Signature:   base64.StdEncoding.EncodeToString(sig),
		PublicKey:   pubB64,
	}
	b, _ := json.Marshal(body)
	resp, err := http.Post(serverURL+"/v1/signal", "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("signal failed: %s", resp.Status)
	}
	return nil
}

// PollSignals retrieves and clears pending signals for this peer.
// The poll is signed (payload signal-poll). The server only drains an inbox
// for a key that is already present in the community.
func PollSignals(serverURL, communityID string, id *protocol.PeerIdentity) ([]map[string]any, error) {
	ts := time.Now().Unix()
	sig := id.Sign(communityID, id.ID, ts, []byte("signal-poll"))
	u, _ := url.Parse(serverURL + "/v1/signal")
	q := u.Query()
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	u.RawQuery = q.Encode()

	resp, err := http.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("poll failed: %s %s", resp.Status, body)
	}
	var out []map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return out, nil
}
