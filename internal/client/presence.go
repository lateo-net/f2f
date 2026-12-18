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

// PresenceReply is what an accepted presence told this client.
// Empty Refresh means the server is not asking for an index. WallRevSet and
// SignalSet are false when those headers are absent, which keeps the older
// polling schedule.
type PresenceReply struct {
	Version    string
	Refresh    string
	IndexHeld  bool
	WallRev    string
	WallRevSet bool
	Signal     bool
	SignalSet  bool
	ThemesRev  string
}

// SendPresence registers or heartbeats with the server for one community.
// name is the nickname covered by the signature when it is not empty.
// The version is the server's, and only when the presence was accepted.
// Refresh is "1" near expiry, "2" when the server has no index for this
// client, and empty when the server is not asking.
func SendPresence(serverURL, communityID, endpoint, name string, id *protocol.PeerIdentity) (PresenceReply, error) {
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
		return PresenceReply{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return PresenceReply{}, fmt.Errorf("presence failed: %s", resp.Status)
	}
	var out PresenceReply
	out.Version = strings.TrimSpace(resp.Header.Get(version.Header))
	out.Refresh = strings.TrimSpace(resp.Header.Get(protocol.IndexRefreshHeader))
	if out.Refresh != "1" && out.Refresh != "2" {
		out.Refresh = ""
	}
	out.IndexHeld = strings.TrimSpace(resp.Header.Get(protocol.IndexHeldHeader)) == "1"
	if rev := strings.TrimSpace(resp.Header.Get(protocol.WallRevHeader)); rev != "" {
		out.WallRev = rev
		out.WallRevSet = true
	}
	out.ThemesRev = strings.TrimSpace(resp.Header.Get(protocol.ThemesHeader))
	switch strings.TrimSpace(resp.Header.Get(protocol.SignalHeader)) {
	case "1":
		out.Signal = true
		out.SignalSet = true
	case "0":
		out.SignalSet = true
	}
	return out, nil
}
