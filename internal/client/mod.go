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

// Moderate asks the server to apply a signed moderation action. Only the creator can succeed.
func Moderate(serverURL, communityID, action, target string, id *protocol.PeerIdentity) error {
	payload := action + "|" + target
	st := SignStamp(communityID, payload, id)

	body := map[string]any{
		"community_id": communityID,
		"peer_id":      id.ID,
		"target":       target,
		"action":       action,
		"timestamp":    st.Timestamp,
		"signature":    st.Signature,
		"public_key":   st.PublicKey,
	}
	b, _ := json.Marshal(body)
	resp, err := PostJSON(serverURL+"/v1/mod", b)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("mod failed: %s", resp.Status)
	}
	return nil
}

// Leave tells the server this peer is dropping the community.
// When the peer is the creator, the server also opens the role for /claim.
func Leave(serverURL, communityID string, id *protocol.PeerIdentity) error {
	return postSigned(serverURL+"/v1/community/leave", communityID, "leave", id)
}

// Transfer hands the creator role to target. Only the current creator can succeed.
func Transfer(serverURL, communityID, target string, id *protocol.PeerIdentity) error {
	return postSigned(serverURL+"/v1/community/transfer", communityID, "transfer|"+target, id)
}

// postSigned sends a role action. payload is the exact bytes covered by the signature.
func postSigned(url, communityID, payload string, id *protocol.PeerIdentity) error {
	st := SignStamp(communityID, payload, id)
	body := map[string]any{
		"community_id": communityID,
		"peer_id":      id.ID,
		"payload":      payload,
		"timestamp":    st.Timestamp,
		"signature":    st.Signature,
		"public_key":   st.PublicKey,
	}
	b, _ := json.Marshal(body)
	resp, err := PostJSON(url, b)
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

// GetRole returns "creator" or "member" for the current peer in a community.
// The read is signed with payload "role".
func GetRole(serverURL, communityID string, id *protocol.PeerIdentity) (string, error) {
	st := SignStamp(communityID, "role", id)
	u, err := url.Parse(strings.TrimRight(serverURL, "/") + "/v1/role")
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", strconv.FormatInt(st.Timestamp, 10))
	q.Set("signature", st.Signature)
	q.Set("public_key", st.PublicKey)
	u.RawQuery = q.Encode()
	resp, err := GetURL(u.String())
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("role failed: %s", resp.Status)
	}
	var out struct {
		Role string `json:"role"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	if out.Role == "" {
		out.Role = "member"
	}
	return out.Role, nil
}
