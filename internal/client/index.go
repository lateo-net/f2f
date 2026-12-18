package client

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"f2f/internal/protocol"
)

// maxFileIndexBody is how many bytes of GET /v1/index this client will buffer.
// The blobs are opaque and can be large. Past this limit the copy is refused
// instead of being read without a bound.
const maxFileIndexBody = 64 << 20

// fileIndexClient does not follow redirects. The signed query must stay on
// the server the user configured.
var fileIndexClient = &http.Client{
	Timeout: 30 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// FetchFileIndex downloads the encrypted file indexes of one community.
// The map key is the peer id and the value is the ciphertext. The search
// text is not sent: the server only stores opaque blobs.
func FetchFileIndex(serverURL, communityID string, id *protocol.PeerIdentity) (map[string][]byte, error) {
	if id == nil {
		return nil, fmt.Errorf("missing identity")
	}
	ts := time.Now().Unix()
	sig := id.Sign(communityID, id.ID, ts, []byte("GET /v1/index"))
	u, err := url.Parse(serverURL + "/v1/index")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("community_id", communityID)
	q.Set("peer_id", id.ID)
	q.Set("timestamp", fmt.Sprintf("%d", ts))
	q.Set("signature", base64.StdEncoding.EncodeToString(sig))
	q.Set("public_key", base64.StdEncoding.EncodeToString(id.PublicKey))
	u.RawQuery = q.Encode()

	resp, err := fileIndexClient.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFileIndexBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFileIndexBody {
		return nil, fmt.Errorf("index too large")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("index fetch: %s", resp.Status)
	}
	var encoded map[string]string
	if err := json.Unmarshal(body, &encoded); err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(encoded))
	for peerID, b64 := range encoded {
		if peerID == "" || peerID == id.ID {
			continue
		}
		blob, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			continue
		}
		out[peerID] = blob
	}
	return out, nil
}
