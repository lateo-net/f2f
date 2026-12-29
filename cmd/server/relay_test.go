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

// postRelayRequest sends one signed relay body to the server handler.
func postRelayRequest(s *Server, body map[string]any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	s.handleRelay(rec, httptest.NewRequest(http.MethodPost, "/v1/relay", bytes.NewReader(raw)))
	return rec
}

// TestRelayRecipientIsSigned checks that changing the destination invalidates
// the peer signature and cannot redirect an already accepted relay frame.
func TestRelayRecipientIsSigned(t *testing.T) {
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

	const payload = "RELAY encrypted-frame"
	ts := time.Now().Unix()
	body := map[string]any{
		"community_id": cid,
		"from":         sender.ID,
		"to":           recipient.ID,
		"payload":      payload,
		"timestamp":    ts,
		"public_key":   base64.StdEncoding.EncodeToString(sender.PublicKey),
	}

	// The legacy signature covers only the ciphertext and must now be refused.
	body["signature"] = base64.StdEncoding.EncodeToString(
		sender.Sign(cid, sender.ID, ts, []byte(payload)),
	)
	if rec := postRelayRequest(s, body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("recipient-independent signature: %d %s", rec.Code, rec.Body.String())
	}

	// A signature over the recipient and payload is accepted and queued once.
	body["signature"] = base64.StdEncoding.EncodeToString(
		sender.Sign(cid, sender.ID, ts, []byte(recipient.ID+"|"+payload)),
	)
	if rec := postRelayRequest(s, body); rec.Code != http.StatusNoContent {
		t.Fatalf("valid relay: %d %s", rec.Code, rec.Body.String())
	}
	c := s.existingCommunity(cid)
	c.mu.RLock()
	queued := len(c.signals[recipient.ID])
	c.mu.RUnlock()
	if queued != 1 {
		t.Fatalf("queued relay messages = %d, want 1", queued)
	}

	// An exact retransmission is idempotent: the client can retry after a lost
	// response without delivering the same frame a second time.
	if rec := postRelayRequest(s, body); rec.Code != http.StatusNoContent {
		t.Fatalf("replayed relay: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.RLock()
	queued = len(c.signals[recipient.ID])
	c.mu.RUnlock()
	if queued != 1 {
		t.Fatalf("exact replay queued %d messages, want 1", queued)
	}

	// Keep the valid signature but change only the routing field.
	body["to"] = sender.ID
	if rec := postRelayRequest(s, body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("retargeted relay: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.RLock()
	queued = len(c.signals[recipient.ID]) + len(c.signals[sender.ID])
	c.mu.RUnlock()
	if queued != 1 {
		t.Fatalf("retargeted request changed the queue length to %d", queued)
	}
}

// TestSilencedSignalAndRelayWrites checks that silence is enforced while the
// community lock is held, and that expiry and unsilence restore both writes.
func TestSilencedSignalAndRelayWrites(t *testing.T) {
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
	c := s.existingCommunity(cid)
	c.mu.Lock()
	c.silenced[sender.ID] = time.Now().Add(time.Hour).Unix()
	c.mu.Unlock()

	ts := time.Now().Unix()
	const payload = "ZGF0YQ=="
	signalBody := map[string]any{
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
	if rec := postSignalRequest(s, signalBody); rec.Code != http.StatusForbidden {
		t.Fatalf("silenced signal: %d %s", rec.Code, rec.Body.String())
	}
	relayBody := map[string]any{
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
	if rec := postRelayRequest(s, relayBody); rec.Code != http.StatusForbidden {
		t.Fatalf("silenced relay: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.RLock()
	queued := len(c.signals[recipient.ID])
	c.mu.RUnlock()
	if queued != 0 {
		t.Fatalf("silenced writes queued %d messages", queued)
	}

	c.mu.Lock()
	c.silenced[sender.ID] = time.Now().Add(-time.Second).Unix()
	c.mu.Unlock()
	if rec := postSignalRequest(s, signalBody); rec.Code != http.StatusNoContent {
		t.Fatalf("expired signal: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.Lock()
	c.silenced[sender.ID] = time.Now().Add(time.Hour).Unix()
	c.mu.Unlock()
	if rec := postRelayRequest(s, relayBody); rec.Code != http.StatusForbidden {
		t.Fatalf("re-silenced relay: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.Lock()
	delete(c.silenced, sender.ID)
	c.mu.Unlock()
	if rec := postRelayRequest(s, relayBody); rec.Code != http.StatusNoContent {
		t.Fatalf("unsilenced relay: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.RLock()
	queued = len(c.signals[recipient.ID])
	c.mu.RUnlock()
	if queued != 2 {
		t.Fatalf("accepted writes queued %d messages, want 2", queued)
	}
}
