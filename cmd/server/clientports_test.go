package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// postPresenceAt sends a signed heartbeat that advertises endpoint.
func postPresenceAt(s *Server, cid string, id *protocol.PeerIdentity, endpoint string) *httptest.ResponseRecorder {
	ts := time.Now().Unix()
	pub := base64.StdEncoding.EncodeToString(id.PublicKey)
	sig := id.Sign(cid, id.ID, ts, protocol.PresenceBody(endpoint, pub, ""))
	body, _ := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      id.ID,
		"endpoint":     endpoint,
		"public_key":   pub,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(sig),
	})
	rec := httptest.NewRecorder()
	s.handlePresence(rec, httptest.NewRequest(http.MethodPost, "/v1/presence", bytes.NewReader(body)))
	return rec
}

// TestPresenceRefusesAPortOutsideTheAdminRanges checks that a configured
// range is published, that an outside port is not stored, and that an
// allowed port still joins. Without ranges, the historical endpoint stays accepted.
func TestPresenceRefusesAPortOutsideTheAdminRanges(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	rec := postPresenceAt(s, cid, id, "127.0.0.1:1")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unrestricted: %d %s", rec.Code, rec.Body.String())
	}

	s, cid = wallChainFixture(t)
	ranges, skipped := protocol.ParsePortRanges([]string{"40000-40010"})
	if len(skipped) != 0 {
		t.Fatalf("skipped %v", skipped)
	}
	s.clientPorts = ranges
	id, err = protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	rec = postPresenceAt(s, cid, id, "127.0.0.1:1")
	if rec.Code != http.StatusForbidden || rec.Body.String() != "port not allowed\n" {
		t.Fatalf("outside: %d %q", rec.Code, rec.Body.String())
	}
	if len(s.communities) != 0 {
		t.Fatal("a refused port created a community")
	}
	rec = postPresenceAt(s, cid, id, "not-an-endpoint")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unparsed: %d %s", rec.Code, rec.Body.String())
	}
	rec = postPresenceAt(s, cid, id, "[::1]:40005")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("inside: %d %s", rec.Code, rec.Body.String())
	}

	info := httptest.NewRecorder()
	s.handleServerInfo(info, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	if !bytes.Contains(info.Body.Bytes(), []byte(`"client_ports":[[40000,40010]]`)) {
		t.Fatalf("info %s", info.Body.String())
	}
}
