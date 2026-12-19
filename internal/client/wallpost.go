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
	"strings"
	"time"

	"f2f/internal/protocol"
)

// WallPost is who may publish on one community wall.
// Creator is the moderator peer id. It can be empty when the role is vacant.
type WallPost struct {
	ModOnly      bool     `json:"mod_only"`
	Creator      string   `json:"creator"`
	Blocked      bool     `json:"blocked"`
	BlockedPeers []string `json:"blocked_peers"`
}

// RestoreWallPoster asks the community moderator to restore one peer's wall privilege.
func RestoreWallPoster(serverURL, communityID, target string, id *protocol.PeerIdentity) error {
	if id == nil {
		return fmt.Errorf("missing identity")
	}
	ts := time.Now().Unix()
	verb := "wallpost-restore|" + target
	sig := id.Sign(communityID, id.ID, ts, []byte(verb))
	body, _ := json.Marshal(map[string]any{"community_id": communityID, "peer_id": id.ID, "restore_peer": target, "timestamp": ts, "signature": base64.StdEncoding.EncodeToString(sig), "public_key": base64.StdEncoding.EncodeToString(id.PublicKey)})
	return wallPostRequest(serverURL, body)
}

// wallPostRequest sends a signed wall setting operation and reports server errors.
func wallPostRequest(serverURL string, body []byte) error {
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(serverURL, "/")+"/v1/community/wall-post", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: serverHTTPTimeout}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		text := strings.TrimSpace(string(msg))
		if text == "" {
			text = resp.Status
		}
		return fmt.Errorf("%s", text)
	}
	return nil
}

// wallPostMode is the signed token for a moderator write.
func wallPostMode(modOnly bool) string {
	if modOnly {
		return "mod"
	}
	return "all"
}

// SetWallPost stores the moderator's choice. The signature covers wallpost|mod or wallpost|all.
func SetWallPost(serverURL, communityID string, modOnly bool, id *protocol.PeerIdentity) error {
	if id == nil {
		return fmt.Errorf("missing identity")
	}
	ts := time.Now().Unix()
	mode := wallPostMode(modOnly)
	sig := id.Sign(communityID, id.ID, ts, []byte("wallpost|"+mode))
	body, _ := json.Marshal(map[string]any{
		"community_id": communityID,
		"peer_id":      id.ID,
		"mod_only":     modOnly,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(serverURL, "/")+"/v1/community/wall-post", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: serverHTTPTimeout}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		text := strings.TrimSpace(string(msg))
		if text == "" {
			text = resp.Status
		}
		return fmt.Errorf("%s", text)
	}
	return nil
}

// GetWallPost reads the flag and the moderator id. Any signed peer may call it.
func GetWallPost(serverURL, communityID string, id *protocol.PeerIdentity) (WallPost, error) {
	var out WallPost
	if id == nil {
		return out, fmt.Errorf("missing identity")
	}
	ts := time.Now().Unix()
	sig := id.Sign(communityID, id.ID, ts, []byte("wallpost-read"))
	q := url.Values{}
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(serverURL, "/")+"/v1/community/wall-post?"+q.Encode(), nil)
	if err != nil {
		return out, err
	}
	resp, err := (&http.Client{Timeout: serverHTTPTimeout}).Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		text := strings.TrimSpace(string(msg))
		if text == "" {
			text = resp.Status
		}
		return out, fmt.Errorf("%s", text)
	}
	if err := json.Unmarshal(msg, &out); err != nil {
		return out, err
	}
	return out, nil
}
