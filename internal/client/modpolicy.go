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

// CommunityPolicy is the text rule of one community.
type CommunityPolicy struct {
	Level  string `json:"level"`
	Prompt string `json:"prompt"`
}

// policyPayload is the signed bytes for a level and a prompt.
// It matches the server: the level, a newline, then the prompt.
func policyPayload(level, prompt string) string {
	return protocol.ModSignPayload(level, prompt)
}

// SetCommunityMod stores the moderator's text policy.
// The signature covers the level and the prompt together.
func SetCommunityMod(serverURL, communityID, level, prompt string, id *protocol.PeerIdentity) error {
	if id == nil {
		return fmt.Errorf("missing identity")
	}
	ts := time.Now().Unix()
	payload := policyPayload(level, prompt)
	sig := id.Sign(communityID, id.ID, ts, []byte(payload))
	body, _ := json.Marshal(map[string]any{
		"community_id": communityID,
		"peer_id":      id.ID,
		"level":        level,
		"prompt":       prompt,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(serverURL, "/")+"/v1/community/mod", bytes.NewReader(body))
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

// GetCommunityMod reads the text policy with both peer and community proofs.
// The prompt is not part of either signed payload; the secret stays client-side.
func GetCommunityMod(serverURL, communityID string, id *protocol.PeerIdentity, communitySecret string) (CommunityPolicy, error) {
	var out CommunityPolicy
	stamp, err := SignStampWithCommunity(communityID, "mod-read", id, communitySecret)
	if err != nil {
		return out, err
	}
	q := url.Values{}
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(stamp.Timestamp, 10))
	q.Set("signature", stamp.Signature)
	q.Set("public_key", stamp.PublicKey)
	q.Set("community_signature", stamp.CommunitySignature)
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(serverURL, "/")+"/v1/community/mod?"+q.Encode(), nil)
	if err != nil {
		return out, err
	}
	resp, err := (&http.Client{Timeout: serverHTTPTimeout}).Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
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
