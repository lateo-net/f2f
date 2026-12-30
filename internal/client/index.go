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
	Timeout:   30 * time.Second,
	Transport: WrapRejoinTransport(http.DefaultTransport),
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// FetchFileIndex downloads the encrypted file indexes of one community.
// The map key is the peer id and the value is the ciphertext. The search
// text is not sent: the server only stores opaque blobs. Both signatures
// cover GET /v1/index, and the community secret stays in this process.
// bodyLimit is the largest response this call will buffer. Zero keeps the
// previous 64 MiB cap, which is what an older server still implies.
func FetchFileIndex(serverURL, communityID string, id *protocol.PeerIdentity, communitySecret string, bodyLimit int64) (map[string][]byte, error) {
	if bodyLimit <= 0 {
		bodyLimit = maxFileIndexBody
	}
	st, err := SignStampWithCommunity(communityID, "GET /v1/index", id, communitySecret)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(serverURL + "/v1/index")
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

	resp, err := fileIndexClient.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, bodyLimit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > bodyLimit {
		return nil, fmt.Errorf("index too large")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, newHTTPStatusErrorFromResponse(resp, fmt.Errorf("index fetch: %s", resp.Status))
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
