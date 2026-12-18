package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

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
	st := SignStamp(communityID, to+"|"+payload, id)

	body := SignalPayload{
		CommunityID: communityID,
		From:        id.ID,
		To:          to,
		Payload:     payload,
		Timestamp:   st.Timestamp,
		Signature:   st.Signature,
		PublicKey:   st.PublicKey,
	}
	b, _ := json.Marshal(body)
	resp, err := PostJSON(serverURL+"/v1/signal", b)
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
	st := SignStamp(communityID, "signal-poll", id)
	u, _ := url.Parse(serverURL + "/v1/signal")
	q := u.Query()
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(st.Timestamp, 10))
	q.Set("signature", st.Signature)
	q.Set("public_key", st.PublicKey)
	u.RawQuery = q.Encode()

	resp, err := GetURL(u.String())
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
