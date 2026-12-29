//go:build linux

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

// postSignalRequest sends one signed signal body to the server handler.
func postSignalRequest(s *Server, body map[string]any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	s.handleSignal(rec, httptest.NewRequest(http.MethodPost, "/v1/signal", bytes.NewReader(raw)))
	return rec
}

// TestSignalReplayIsAcknowledgedWithoutDuplicate checks that a retransmitted
// valid signal does not fill the recipient's bounded inbox twice.
func TestSignalReplayIsAcknowledgedWithoutDuplicate(t *testing.T) {
	s, cid := wallChainFixture(t)
	sender, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, sender)
	announcePresence(t, s, cid, recipient)

	ts := time.Now().Unix()
	const payload = "ZGF0YQ=="
	body := map[string]any{
		"community_id": cid,
		"from":         sender.ID,
		"to":           recipient.ID,
		"payload":      payload,
		"timestamp":    ts,
		"public_key":   base64.StdEncoding.EncodeToString(sender.PublicKey),
		"signature": base64.StdEncoding.EncodeToString(
			sender.Sign(cid, sender.ID, ts, []byte(recipient.ID+"|"+payload)),
		),
	}
	if rec := postSignalRequest(s, body); rec.Code != http.StatusNoContent {
		t.Fatalf("first signal: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postSignalRequest(s, body); rec.Code != http.StatusNoContent {
		t.Fatalf("replayed signal: %d %s", rec.Code, rec.Body.String())
	}

	c := s.existingCommunity(cid)
	c.mu.RLock()
	queued := len(c.signals[recipient.ID])
	c.mu.RUnlock()
	if queued != 1 {
		t.Fatalf("queued signals = %d, want 1", queued)
	}
}
