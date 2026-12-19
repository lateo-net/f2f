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

// WordFilter is the chat word-list flag for one community.
// Override is "on", "off", or empty when the community follows the server.
type WordFilter struct {
	Enabled  bool   `json:"enabled"`
	Override string `json:"override"`
}

// wordFilterMode is the signed token for a moderator write.
func wordFilterMode(enabled bool) string {
	if enabled {
		return "on"
	}
	return "off"
}

// SetWordFilter stores the moderator's choice. The signature covers wordfilter|on or wordfilter|off.
func SetWordFilter(serverURL, communityID string, enabled bool, id *protocol.PeerIdentity) error {
	if id == nil {
		return fmt.Errorf("missing identity")
	}
	ts := time.Now().Unix()
	mode := wordFilterMode(enabled)
	sig := id.Sign(communityID, id.ID, ts, []byte("wordfilter|"+mode))
	body, _ := json.Marshal(map[string]any{
		"community_id": communityID,
		"peer_id":      id.ID,
		"enabled":      enabled,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(serverURL, "/")+"/v1/community/word-filter", bytes.NewReader(body))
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

// GetWordFilter reads the effective flag and the override. Any signed peer may call it.
func GetWordFilter(serverURL, communityID string, id *protocol.PeerIdentity) (WordFilter, error) {
	var out WordFilter
	if id == nil {
		return out, fmt.Errorf("missing identity")
	}
	ts := time.Now().Unix()
	sig := id.Sign(communityID, id.ID, ts, []byte("wordfilter-read"))
	q := url.Values{}
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(ts, 10))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(serverURL, "/")+"/v1/community/word-filter?"+q.Encode(), nil)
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
