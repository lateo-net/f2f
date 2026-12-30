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
	PeerID         string `json:"peer_id"`
	Endpoint       string `json:"endpoint"`
	PublicEndpoint string `json:"public_endpoint,omitempty"`
	PublicIP       string `json:"public_ip,omitempty"`
	PublicKey      string `json:"public_key"`
	Name           string `json:"name,omitempty"`
	LastSeen       int64  `json:"last_seen"`
	Version        string `json:"version,omitempty"`
	Compat         *int   `json:"compat,omitempty"`
}

type PeersResponse struct {
	Peers []PeerInfo `json:"peers"`
}

// PeerEvent is one presence change pushed by the server.
type PeerEvent struct {
	Seq            int64  `json:"seq"`
	PeerID         string `json:"peer_id"`
	Endpoint       string `json:"endpoint,omitempty"`
	PublicEndpoint string `json:"public_endpoint,omitempty"`
	PublicIP       string `json:"public_ip,omitempty"`
	Name           string `json:"name,omitempty"`
	Version        string `json:"version,omitempty"`
	Compat         *int   `json:"compat,omitempty"`
	Online         bool   `json:"online"`
}

// PeerEventPage is the long-poll reply. Reset means the client missed events
// and should reload the full peer list.
type PeerEventPage struct {
	Events []PeerEvent `json:"events"`
	Seq    int64       `json:"seq"`
	Reset  bool        `json:"reset,omitempty"`
}

// WaitPeerEvents blocks until the server has a presence change after since, or the request ends.
// hc should allow at least 30 seconds. A dedicated server answers after 16 seconds when nothing changed.
// Shared hosting answers at once, and the client calls this only when /v1/info says the server holds the read.
func WaitPeerEvents(serverURL, communityID string, since int64, id *protocol.PeerIdentity, communitySecret string, hc *http.Client) (PeerEventPage, error) {
	if hc == nil {
		hc = peerEventClient
	}
	st, err := SignStampWithCommunity(communityID, "events", id, communitySecret)
	if err != nil {
		return PeerEventPage{}, err
	}
	u, err := url.Parse(serverURL + "/v1/peer-events")
	if err != nil {
		return PeerEventPage{}, err
	}
	q := u.Query()
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", fmt.Sprintf("%d", st.Timestamp))
	q.Set("signature", st.Signature)
	q.Set("public_key", st.PublicKey)
	q.Set("community_signature", st.CommunitySignature)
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
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&page); err != nil {
		return PeerEventPage{}, err
	}
	return page, nil
}

// FetchPeers returns the list of other peers in the community.
func FetchPeers(serverURL, communityID string, id *protocol.PeerIdentity, communitySecret string) ([]PeerInfo, error) {
	return fetchPeers(httpClient, serverURL, communityID, id, communitySecret)
}

// FetchPeersWithin reloads the member list with a short deadline. An incoming
// handshake uses it so a peer that just joined can be admitted before the
// dialer abandons the nonce exchange.
func FetchPeersWithin(serverURL, communityID string, id *protocol.PeerIdentity, communitySecret string, timeout time.Duration) ([]PeerInfo, error) {
	if timeout <= 0 {
		return FetchPeers(serverURL, communityID, id, communitySecret)
	}
	hc := &http.Client{Timeout: timeout, Transport: httpClient.Transport}
	return fetchPeers(hc, serverURL, communityID, id, communitySecret)
}

// fetchPeers loads one signed member list with the supplied HTTP client.
func fetchPeers(hc *http.Client, serverURL, communityID string, id *protocol.PeerIdentity, communitySecret string) ([]PeerInfo, error) {
	st, err := SignStampWithCommunity(communityID, "list", id, communitySecret)
	if err != nil {
		return nil, err
	}

	u, err := url.Parse(serverURL + "/v1/peers")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", fmt.Sprintf("%d", st.Timestamp))
	q.Set("signature", st.Signature)
	q.Set("public_key", st.PublicKey)
	q.Set("community_signature", st.CommunitySignature)
	u.RawQuery = q.Encode()

	resp, err := hc.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("peers failed: %s %s", resp.Status, body)
	}

	var out PeersResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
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
	pub := ed25519.PublicKey(pubBytes)
	if !protocol.PeerMatchesKey(pub, peerID) {
		return nil, fmt.Errorf("peer id does not match public key")
	}
	return pub, nil
}
