package client

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"time"

	"f2f/internal/protocol"
)

// Stamp is the timestamp, signature, and public key of one signed request.
type Stamp struct {
	Timestamp int64
	Signature string
	PublicKey string
}

// SignStamp signs payload for this identity and returns the wire fields.
// The timestamp is the current Unix second, matching protocol.Verify.
func SignStamp(communityID, payload string, id *protocol.PeerIdentity) Stamp {
	ts := time.Now().Unix()
	sig := id.Sign(communityID, id.ID, ts, []byte(payload))
	return Stamp{
		Timestamp: ts,
		Signature: base64.StdEncoding.EncodeToString(sig),
		PublicKey: base64.StdEncoding.EncodeToString(id.PublicKey),
	}
}

// PostJSON sends one JSON body with the shared client.
func PostJSON(url string, body []byte) (*http.Response, error) {
	return httpClient.Post(url, "application/json", bytes.NewReader(body))
}

// GetURL fetches one URL with the shared client.
func GetURL(rawURL string) (*http.Response, error) {
	return httpClient.Get(rawURL)
}
