package client

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"f2f/internal/protocol"
)

// TestRelayMessageSignsRecipient verifies the wire signature covers both the
// destination and the encrypted payload, rather than only the payload.
func TestRelayMessageSignsRecipient(t *testing.T) {
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cid := protocol.CommunityID("relay-test", "secret")
	const recipient = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			CommunityID string `json:"community_id"`
			From        string `json:"from"`
			To          string `json:"to"`
			Payload     string `json:"payload"`
			Timestamp   int64  `json:"timestamp"`
			Signature   string `json:"signature"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		sig, err := base64.StdEncoding.DecodeString(req.Signature)
		if err != nil {
			http.Error(w, "bad signature", http.StatusBadRequest)
			return
		}
		if req.CommunityID != cid || req.From != id.ID || req.To != recipient ||
			!protocol.Verify(id.PublicKey, cid, id.ID, req.Timestamp, []byte(req.To+"|"+req.Payload), sig) {
			http.Error(w, "bad signature", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	if err := RelayMessage(server.URL, cid, "secret", recipient, "hello", id); err != nil {
		t.Fatalf("RelayMessage rejected its signed recipient: %v", err)
	}
}
