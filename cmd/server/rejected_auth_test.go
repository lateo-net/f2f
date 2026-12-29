//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// postPresenceWithProof sends a heartbeat with an explicitly chosen community
// proof, allowing tests to exercise rejection before the first admission.
func postPresenceWithProof(s *Server, cid string, id *protocol.PeerIdentity, proof string) *httptest.ResponseRecorder {
	ts := time.Now().Unix()
	pub := base64.StdEncoding.EncodeToString(id.PublicKey)
	payload := protocol.PresenceBody("127.0.0.1:40000", "", pub, "")
	sig := id.Sign(cid, id.ID, ts, payload)
	body, _ := json.Marshal(map[string]any{
		"community_id":        cid,
		"community_signature": proof,
		"peer_id":             id.ID,
		"endpoint":            "127.0.0.1:40000",
		"public_key":          pub,
		"timestamp":           ts,
		"signature":           base64.StdEncoding.EncodeToString(sig),
	})
	rec := httptest.NewRecorder()
	s.handlePresence(rec, httptest.NewRequest(http.MethodPost, "/v1/presence", bytes.NewReader(body)))
	return rec
}

// TestRejectedPresenceDoesNotPublishCommunity checks both sides of the
// authentication failure: an approved row with a bad proof and an unknown id
// must not create an in-memory community or reveal different responses.
func TestRejectedPresenceDoesNotPublishCommunity(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	known := postPresenceWithProof(s, cid, id, "not-a-signature")
	if known.Code != http.StatusUnauthorized {
		t.Fatalf("known bad proof: %d %s", known.Code, known.Body.String())
	}
	if len(s.communities) != 0 {
		t.Fatal("rejected presence published a community")
	}

	unknownCID := strings.Repeat("a", 64)
	unknown := postPresenceWithProof(s, unknownCID, id, "not-a-signature")
	if unknown.Code != known.Code || unknown.Body.String() != known.Body.String() {
		t.Fatalf("unknown response differs: known=%d %q unknown=%d %q", known.Code, known.Body.String(), unknown.Code, unknown.Body.String())
	}
	if len(s.communities) != 0 {
		t.Fatal("unknown presence published a community")
	}
}

// TestRejectedSensitiveReadDoesNotPublishCommunity checks that a bad community
// proof cannot turn a persisted approved row into an active read context.
func TestRejectedSensitiveReadDoesNotPublishCommunity(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	q := signedSensitiveReadQuery(cid, id, "GET /v1/index", "wrong-payload")
	rec := httptest.NewRecorder()
	s.handleIndex(rec, httptest.NewRequest(http.MethodGet, "/v1/index?"+q.Encode(), nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad proof: %d %s", rec.Code, rec.Body.String())
	}
	if len(s.communities) != 0 {
		t.Fatal("rejected read published a community")
	}
}
