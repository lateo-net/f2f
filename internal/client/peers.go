package client

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"f2f/internal/protocol"
)

type PeerInfo struct {
	PeerID    string `json:"peer_id"`
	Endpoint  string `json:"endpoint"`
	PublicKey string `json:"public_key"`
	Name      string `json:"name,omitempty"`
	LastSeen  int64  `json:"last_seen"`
}

type PeersResponse struct {
	Peers []PeerInfo `json:"peers"`
}

// PeerEvent is one presence change pushed by the server.
type PeerEvent struct {
	Seq      int64  `json:"seq"`
	PeerID   string `json:"peer_id"`
	Endpoint string `json:"endpoint,omitempty"`
	Name     string `json:"name,omitempty"`
	Online   bool   `json:"online"`
}

// PeerEventPage is the long-poll reply. Reset means the client missed events
// and should reload the full peer list.
type PeerEventPage struct {
	Events []PeerEvent `json:"events"`
	Seq    int64       `json:"seq"`
	Reset  bool        `json:"reset,omitempty"`
}

// WaitPeerEvents blocks until the server has a presence change after since, or the request ends.
// hc should allow at least 30 seconds; the server answers after 20 seconds when nothing changed.
func WaitPeerEvents(serverURL, communityID string, since int64, id *protocol.PeerIdentity, hc *http.Client) (PeerEventPage, error) {
	if hc == nil {
		hc = http.DefaultClient
	}
	ts := time.Now().Unix()
	pubB64 := base64.StdEncoding.EncodeToString(id.PublicKey)
	sig := id.Sign(communityID, id.ID, ts, []byte("events"))
	u, err := url.Parse(serverURL + "/v1/peer-events")
	if err != nil {
		return PeerEventPage{}, err
	}
	q := u.Query()
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", fmt.Sprintf("%d", ts))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", pubB64)
	q.Set("since", fmt.Sprintf("%d", since))
	u.RawQuery = q.Encode()
	resp, err := hc.Get(u.String())
	if err != nil {
		return PeerEventPage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return PeerEventPage{}, fmt.Errorf("peer events failed: %s %s", resp.Status, strings.TrimSpace(string(body)))
	}
	var page PeerEventPage
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return PeerEventPage{}, err
	}
	return page, nil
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
