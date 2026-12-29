//go:build linux

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// TestIndexPostLogsIndexReceived checks the complete signed upload path and
// the server receipt log used to confirm that the index was accepted.
func TestIndexPostLogsIndexReceived(t *testing.T) {
	s, cid := wallChainFixture(t)
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)

	blob := []byte("encrypted-index-payload")
	encoded := base64.StdEncoding.EncodeToString(blob)
	ts := time.Now().Unix()
	signature := id.Sign(cid, id.ID, ts, []byte(encoded))
	body, err := json.Marshal(map[string]any{
		"community_id": cid,
		"peer_id":      id.ID,
		"blob":         encoded,
		"timestamp":    ts,
		"signature":    base64.StdEncoding.EncodeToString(signature),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
	})
	if err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	previousLogOutput := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previousLogOutput) })

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/index", bytes.NewReader(body))
	s.handleIndex(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST /v1/index: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logs.String(), "index received") {
		t.Fatalf("missing index receipt log: %s", logs.String())
	}

	community := s.existingCommunity(cid)
	if community == nil {
		t.Fatal("index upload did not load the community")
	}
	community.mu.RLock()
	stored := append([]byte(nil), community.indexes[id.ID]...)
	community.mu.RUnlock()
	if !bytes.Equal(stored, blob) {
		t.Fatalf("stored index = %x, want %x", stored, blob)
	}
}
