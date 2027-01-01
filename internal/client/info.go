package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"f2f/internal/protocol"
)

// creatorInfoLimit bounds a signed /v1/info body. The moderator warnings are
// a short list; a larger reply is refused rather than decoded without a cap.
const creatorInfoLimit = 8192

// exposureItemLimit caps the moderator warnings kept from one reply.
const exposureItemLimit = 32

// ExposureItem is one moderator warning returned by a signed /v1/info read.
type ExposureItem struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Port     int    `json:"port,omitempty"`
}

// CreatorInfo is the moderator-only detail returned by a signed /v1/info read.
type CreatorInfo struct {
	Level        string
	Percent      int
	Exposure     []ExposureItem
	ExposurePort int
}

// GetIndexMemory asks for the creator-only index-pressure detail from /v1/info.
// The signed payload is "info"; the community secret stays in this process and
// is used only to produce the derived-community proof.
func GetIndexMemory(serverURL, communityID string, id *protocol.PeerIdentity, communitySecret string) (string, int, error) {
	info, err := GetCreatorInfo(serverURL, communityID, id, communitySecret)
	if err != nil {
		return "", 0, err
	}
	return info.Level, info.Percent, nil
}

// GetCreatorInfo asks for the moderator-only fields of /v1/info.
// Exposure warnings stay off the public probe.
func GetCreatorInfo(serverURL, communityID string, id *protocol.PeerIdentity, communitySecret string) (CreatorInfo, error) {
	if id == nil || communityID == "" || communitySecret == "" {
		return CreatorInfo{}, fmt.Errorf("index memory credentials are incomplete")
	}
	st, err := SignStampWithCommunity(communityID, "info", id, communitySecret)
	if err != nil {
		return CreatorInfo{}, err
	}
	u, err := url.Parse(strings.TrimRight(serverURL, "/") + "/v1/info")
	if err != nil {
		return CreatorInfo{}, err
	}
	q := u.Query()
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(st.Timestamp, 10))
	q.Set("signature", st.Signature)
	q.Set("public_key", st.PublicKey)
	q.Set("community_signature", st.CommunitySignature)
	u.RawQuery = q.Encode()
	resp, err := GetURL(u.String())
	if err != nil {
		return CreatorInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return CreatorInfo{}, fmt.Errorf("index memory info failed: %s", resp.Status)
	}
	var out struct {
		Level        string          `json:"index_memory"`
		Pct          int             `json:"index_memory_percent"`
		Exposure     json.RawMessage `json:"exposure"`
		ExposurePort int             `json:"exposure_port"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, creatorInfoLimit)).Decode(&out); err != nil {
		return CreatorInfo{}, err
	}
	return CreatorInfo{Level: out.Level, Percent: out.Pct, Exposure: decodeExposure(out.Exposure), ExposurePort: out.ExposurePort}, nil
}

// decodeExposure reads the moderator warnings. An older server still sends
// bare codes; those stay visible, at moderate severity.
func decodeExposure(raw json.RawMessage) []ExposureItem {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var items []ExposureItem
	if err := json.Unmarshal(raw, &items); err == nil {
		return clipExposure(items)
	}
	var codes []string
	if err := json.Unmarshal(raw, &codes); err != nil {
		return nil
	}
	items = make([]ExposureItem, 0, len(codes))
	for _, code := range codes {
		items = append(items, ExposureItem{Code: code, Severity: "moderate"})
	}
	return clipExposure(items)
}

// clipExposure keeps a short list of named warnings and a known severity.
func clipExposure(items []ExposureItem) []ExposureItem {
	if len(items) == 0 {
		return nil
	}
	if len(items) > exposureItemLimit {
		items = items[:exposureItemLimit]
	}
	out := make([]ExposureItem, 0, len(items))
	for _, item := range items {
		item.Code = strings.TrimSpace(item.Code)
		if item.Code == "" {
			continue
		}
		switch item.Severity {
		case "high", "moderate", "low":
		default:
			item.Severity = "moderate"
		}
		if item.Port < 1 || item.Port > 65535 {
			item.Port = 0
		}
		out = append(out, item)
	}
	return out
}
