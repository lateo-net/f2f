package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"f2f/internal/files"
)

// newRelayStateTestClient builds a client with isolated local state.
func newRelayStateTestClient(t *testing.T) *Client {
	t.Helper()
	t.Setenv("F2F_CLIENT_DIR", t.TempDir())
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// relayTestFrame encodes one protocol frame for a relay allowlist test.
func relayTestFrame(t *testing.T, typ string, value any) []byte {
	t.Helper()
	frame, err := files.Encode(typ, value)
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

// TestRelayFrameAllowlist checks the frames that relay senders can produce.
func TestRelayFrameAllowlist(t *testing.T) {
	deliveryID := strings.Repeat("d", 32)
	allowed := [][]byte{
		[]byte("CHAT hello"),
		[]byte("PM hello"),
		[]byte("PROFILE {}"),
		[]byte("WALL hello"),
		[]byte("DELIVERY_ACK " + deliveryID),
		[]byte("DELIVERY " + deliveryID + "\nCHAT hello"),
		[]byte("DELIVERY " + deliveryID + "\nPM hello"),
	}
	for _, frame := range allowed {
		if !relayFrameAllowed(frame) {
			t.Errorf("allowed relay frame rejected: %q", frame)
		}
	}

	rejected := [][]byte{
		files.EncodeBinaryData("file.txt", 0, []byte("x"), true),
		relayTestFrame(t, "SEARCH", files.SearchReq{Query: "file"}),
		relayTestFrame(t, "SEARCH_RESP", files.SearchResp{}),
		relayTestFrame(t, "GET", files.GetReq{Name: "file.txt"}),
		[]byte("VOICE dddddddddddddddddddddddddddddddd.pm.ZGF0YQ=="),
		[]byte("DELIVERY " + deliveryID + "\nGET {}"),
		[]byte("DELIVERY_ACK not-an-id"),
		[]byte("CHAT"),
	}
	for _, frame := range rejected {
		if relayFrameAllowed(frame) {
			t.Errorf("file/control relay frame allowed: %q", frame)
		}
	}
}

// TestHandleRelayMessageChecksCommunityAdmission checks that the wrapper keeps
// the common handler's community-scoped admission checks.
func TestHandleRelayMessageChecksCommunityAdmission(t *testing.T) {
	c := newRelayStateTestClient(t)
	const community = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const otherCommunity = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	const peer = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	c.peers[community] = []PeerView{{PeerID: peer}}

	c.handleRelayMessage(peer, community, []byte("CHAT hello"))
	if got := len(c.chat[community]); got != 1 {
		t.Fatalf("admitted relay chat stored %d messages, want 1", got)
	}
	c.handleRelayMessage(peer, otherCommunity, []byte("CHAT wrong community"))
	if got := len(c.chat[otherCommunity]); got != 0 {
		t.Fatalf("relay chat crossed communities: %d messages", got)
	}
	c.handleRelayMessage(strings.Repeat("e", 64), community, []byte("CHAT revoked sender"))
	if got := len(c.chat[community]); got != 1 {
		t.Fatalf("unadmitted relay chat stored %d messages, want 1", got)
	}
}

// TestStateOmitsCommunitySecrets checks the authenticated browser snapshot.
func TestStateOmitsCommunitySecrets(t *testing.T) {
	c := newRelayStateTestClient(t)
	const secret = "community-secret-must-not-leak"
	c.config.Communities = []CommunityConfig{{Name: "friends", ID: "community-id", Secret: secret}}
	c.config.UIToken = "ui-token"

	req := httptest.NewRequest(http.MethodGet, "/state", nil)
	req.Header.Set("X-F2F-Token", "ui-token")
	rec := httptest.NewRecorder()
	c.handleUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /state: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatal("authenticated state response contains a community secret")
	}
	var payload struct {
		Communities []map[string]any `json:"communities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Communities) != 1 {
		t.Fatalf("state returned %d communities, want 1", len(payload.Communities))
	}
	if _, exposed := payload.Communities[0]["secret"]; exposed {
		t.Fatal("state community entry still has a secret field")
	}
	if payload.Communities[0]["id"] != "community-id" {
		t.Fatalf("state community id = %v", payload.Communities[0]["id"])
	}
}
