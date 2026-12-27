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

// GetIndexMemory asks for the creator-only index-pressure detail from /v1/info.
// The signed payload is "info"; the community secret stays in this process and
// is used only to produce the derived-community proof.
func GetIndexMemory(serverURL, communityID string, id *protocol.PeerIdentity, communitySecret string) (string, int, error) {
	if id == nil || communityID == "" || communitySecret == "" {
		return "", 0, fmt.Errorf("index memory credentials are incomplete")
	}
	st, err := SignStampWithCommunity(communityID, "info", id, communitySecret)
	if err != nil {
		return "", 0, err
	}
	u, err := url.Parse(strings.TrimRight(serverURL, "/") + "/v1/info")
	if err != nil {
		return "", 0, err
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
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("index memory info failed: %s", resp.Status)
	}
	var out struct {
		Level string `json:"index_memory"`
		Pct   int    `json:"index_memory_percent"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out); err != nil {
		return "", 0, err
	}
	return out.Level, out.Pct, nil
}
