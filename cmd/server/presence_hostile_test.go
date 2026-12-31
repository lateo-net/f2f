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

// TestPresenceRelaysNonConformingNameForClientValidation checks that the server
// does not enforce the display limit itself: a correctly signed older or
// hostile name remains available so each client can truncate and flag it.
func TestPresenceRelaysNonConformingNameForClientValidation(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("x", 17)
	ts := time.Now().Unix()
	pub := base64.StdEncoding.EncodeToString(id.PublicKey)
	payload := protocol.PresenceBody("127.0.0.1:40000", "", pub, name)
	body, err := json.Marshal(map[string]any{
		"community_id":        cid,
		"community_signature": testCommunityProof(cid, id, ts, string(payload)),
		"peer_id":             id.ID,
		"endpoint":            "127.0.0.1:40000",
		"public_key":          pub,
		"name":                name,
		"timestamp":           ts,
		"signature":           base64.StdEncoding.EncodeToString(id.Sign(cid, id.ID, ts, payload)),
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handlePresence(rec, httptest.NewRequest(http.MethodPost, "/v1/presence", bytes.NewReader(body)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("presence with older name refused: %d %s", rec.Code, rec.Body.String())
	}
	community := s.existingCommunity(cid)
	if community == nil {
		t.Fatal("accepted presence did not load the community")
	}
	community.mu.RLock()
	got := community.peers[id.ID].Name
	community.mu.RUnlock()
	if got != name {
		t.Fatalf("server changed the received name before clients could validate it: %q", got)
	}
}
