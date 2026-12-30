package client

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/version"
)

// ErrCommunityMigration asks the creator to rotate a legacy community key.
var ErrCommunityMigration = errors.New("community migration required")

type PresencePayload struct {
	CommunityID        string `json:"community_id"`
	CommunitySignature string `json:"community_signature"`
	PeerID             string `json:"peer_id"`
	Endpoint           string `json:"endpoint"`
	PublicEndpoint     string `json:"public_endpoint,omitempty"`
	PublicKey          string `json:"public_key"`
	Name               string `json:"name,omitempty"`
	Version            string `json:"version,omitempty"`
	Compat             int    `json:"compat,omitempty"`
	Timestamp          int64  `json:"timestamp"`
	Signature          string `json:"signature"`
}

// PresenceReply is what an accepted presence told this client.
// Empty Refresh means the server is not asking for an index. WallRevSet and
// SignalSet are false when those headers are absent, which keeps the older
// polling schedule.
type PresenceReply struct {
	Version       string
	Refresh       string
	IndexHeld     bool
	WallRev       string
	WallRevSet    bool
	Signal        bool
	SignalSet     bool
	ThemesRev     string
	PollsCount    int
	PollsCountSet bool
	IdeasCount    int
	IdeasCountSet bool
	SecretGen     int
	SecretGenSet  bool
	SecretDue     bool
	SecretDueSet  bool
}

// SendPresence registers or heartbeats with the server for one community.
// endpoint is the private declared address and publicEndpoint is the optional
// port-forwarded public address; both are covered by the signature.
// name is the nickname covered by the signature when it is not empty.
// The version is the server's, and only when the presence was accepted.
// Refresh is "1" near expiry, "2" when the server has no index for this
// client, and empty when the server is not asking.
func SendPresence(serverURL, communityID, endpoint, publicEndpoint, name string, id *protocol.PeerIdentity, communitySecret string) (PresenceReply, error) {
	if id == nil {
		return PresenceReply{}, fmt.Errorf("peer identity is required")
	}
	// The server trims and validates the nickname before reconstructing the
	// signed payload. Do the same here so a hand-edited config cannot make the
	// client sign bytes that the server will reject.
	name, ok := protocol.CleanNickname(name)
	if !ok || !protocol.ValidPresenceEndpoint(endpoint) || !protocol.ValidPresenceEndpoint(publicEndpoint) {
		return PresenceReply{}, fmt.Errorf("invalid presence name or endpoint")
	}
	communityKey, err := protocol.DeriveCommunityKey(communityID, communitySecret)
	if err != nil {
		return PresenceReply{}, err
	}
	ts := time.Now().Unix()
	pubB64 := base64.StdEncoding.EncodeToString(id.PublicKey)
	payload := protocol.PresenceBody(endpoint, publicEndpoint, pubB64, name)
	sig := id.Sign(communityID, id.ID, ts, payload)
	communitySig := communityKey.Sign(communityID, id.ID, ts, payload)

	body := PresencePayload{
		CommunityID:        communityID,
		CommunitySignature: base64.StdEncoding.EncodeToString(communitySig),
		PeerID:             id.ID,
		Endpoint:           endpoint,
		PublicEndpoint:     publicEndpoint,
		PublicKey:          pubB64,
		Name:               name,
		Version:            version.Current(),
		Compat:             protocol.Compat,
		Timestamp:          ts,
		Signature:          base64.StdEncoding.EncodeToString(sig),
	}
	b, _ := json.Marshal(body)

	req, err := http.NewRequest(http.MethodPost, serverURL+"/v1/presence", bytes.NewReader(b))
	if err != nil {
		return PresenceReply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := DoWithRetry(req, 3)
	if err != nil {
		return PresenceReply{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUpgradeRequired {
		return PresenceReply{}, ErrCommunityMigration
	}
	if resp.StatusCode != http.StatusNoContent {
		return PresenceReply{}, newHTTPStatusErrorFromResponse(resp, fmt.Errorf("presence failed: %s", resp.Status))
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
	if value := strings.TrimSpace(resp.Header.Get(protocol.PollsCountHeader)); value != "" {
		if count, err := strconv.Atoi(value); err == nil && count >= 0 {
			out.PollsCount = count
			out.PollsCountSet = true
		}
	}
	if value := strings.TrimSpace(resp.Header.Get(protocol.IdeasCountHeader)); value != "" {
		if count, err := strconv.Atoi(value); err == nil && count >= 0 {
			out.IdeasCount = count
			out.IdeasCountSet = true
		}
	}
	if value := strings.TrimSpace(resp.Header.Get(protocol.SecretGenerationHeader)); value != "" {
		if gen, err := strconv.Atoi(value); err == nil && gen >= 0 {
			out.SecretGen = gen
			out.SecretGenSet = true
		}
	}
	switch strings.TrimSpace(resp.Header.Get(protocol.SecretDueHeader)) {
	case "1":
		out.SecretDue = true
		out.SecretDueSet = true
	case "0":
		out.SecretDueSet = true
	}
	switch strings.TrimSpace(resp.Header.Get(protocol.SignalHeader)) {
	case "1":
		out.Signal = true
		out.SignalSet = true
	case "0":
		out.SignalSet = true
	}
	return out, nil
}
