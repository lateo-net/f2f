package client

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"time"

	"f2f/internal/protocol"
)

// Stamp is the timestamp, signature, and public key of one signed request.
type Stamp struct {
	Timestamp          int64
	Signature          string
	PublicKey          string
	CommunitySignature string
}

// SignStamp signs payload for this identity and returns the wire fields.
// The timestamp is the current Unix second, matching protocol.Verify. A nil
// identity returns an unsigned stamp so callers cannot panic while handling
// a temporarily missing local key.
func SignStamp(communityID, payload string, id *protocol.PeerIdentity) Stamp {
	ts := time.Now().Unix()
	if id == nil {
		return Stamp{Timestamp: ts}
	}
	sig := id.Sign(communityID, id.ID, ts, []byte(payload))
	return Stamp{
		Timestamp: ts,
		Signature: base64.StdEncoding.EncodeToString(sig),
		PublicKey: base64.StdEncoding.EncodeToString(id.PublicKey),
	}
}

// SignStampWithCommunity adds a derived-community-key proof to the peer
// signature. The secret is used only in this client process and is never put in
// the returned wire fields.
func SignStampWithCommunity(communityID, payload string, id *protocol.PeerIdentity, communitySecret string) (Stamp, error) {
	if id == nil {
		return Stamp{}, fmt.Errorf("missing identity")
	}
	communityKey, err := protocol.DeriveCommunityKey(communityID, communitySecret)
	if err != nil {
		return Stamp{}, err
	}
	st := SignStamp(communityID, payload, id)
	st.CommunitySignature = base64.StdEncoding.EncodeToString(
		communityKey.Sign(communityID, id.ID, st.Timestamp, []byte(payload)),
	)
	return st, nil
}

// PostJSON sends one JSON body with the shared client.
func PostJSON(url string, body []byte) (*http.Response, error) {
	return httpClient.Post(url, "application/json", bytes.NewReader(body))
}

// GetURL fetches one URL with the shared client.
func GetURL(rawURL string) (*http.Response, error) {
	return httpClient.Get(rawURL)
}
