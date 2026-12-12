package client

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"f2f/internal/protocol"
)

// HookResult is the moderator's view of a workflow hook.
// Token is set only for enable and rotate. Events is set for pull, and the server has already deleted them.
type HookResult struct {
	Enabled bool     `json:"enabled"`
	Token   string   `json:"token,omitempty"`
	Events  []string `json:"events,omitempty"`
}

// HookAction sends a signed workflow-hook command.
// action is enable, rotate, disable, status, or pull.
func HookAction(serverURL, communityID, action string, id *protocol.PeerIdentity) (HookResult, error) {
	switch action {
	case "enable", "rotate", "disable", "status", "pull":
	default:
		return HookResult{}, fmt.Errorf("bad hook action")
	}
	if id == nil {
		return HookResult{}, fmt.Errorf("missing identity")
	}
	payload := "hook|" + action
	ts := time.Now().Unix()
	sig := id.Sign(communityID, id.ID, ts, []byte(payload))
	body, _ := json.Marshal(map[string]any{
		"community_id": communityID,
		"peer_id":      id.ID,
		"payload":      payload,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(serverURL, "/")+"/v1/community/hook", bytes.NewReader(body))
	if err != nil {
		return HookResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return HookResult{}, err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		text := strings.TrimSpace(string(msg))
		if text == "" {
			text = resp.Status
		}
		return HookResult{}, fmt.Errorf("%s", text)
	}
	var out HookResult
	if err := json.Unmarshal(msg, &out); err != nil {
		return HookResult{}, err
	}
	if out.Events == nil {
		out.Events = []string{}
	}
	return out, nil
}
