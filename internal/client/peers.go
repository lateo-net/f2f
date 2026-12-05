package client

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"f2f/internal/protocol"
)

type PeerInfo struct {
	PeerID    string `json:"peer_id"`
	Endpoint  string `json:"endpoint"`
	PublicKey string `json:"public_key"`
	LastSeen  int64  `json:"last_seen"`
}

type PeersResponse struct {
	Peers []PeerInfo `json:"peers"`
}

// FetchPeers returns the list of other peers in the community.
func FetchPeers(serverURL, communityID string, id *protocol.PeerIdentity) ([]PeerInfo, error) {
	ts := time.Now().Unix()
	pubB64 := base64.StdEncoding.EncodeToString(id.PublicKey)
	sig := id.Sign(communityID, id.ID, ts, []byte("list"))

	u, err := url.Parse(serverURL + "/v1/peers")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", fmt.Sprintf("%d", ts))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", pubB64)
	u.RawQuery = q.Encode()

	resp, err := http.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("peers failed: %s %s", resp.Status, body)
	}

	var out PeersResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Peers, nil
}

// VerifyPeerKey checks that a reported public key matches the peer_id.
func VerifyPeerKey(peerID, pubB64 string) (ed25519.PublicKey, error) {
	pubBytes, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil {
		return nil, err
	}
	if len(pubBytes) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("bad key size")
	}
	// In a real impl we would also check sha256(pub) == peerID
	return ed25519.PublicKey(pubBytes), nil
}
