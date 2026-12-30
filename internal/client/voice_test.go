package client

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// TestSendVoiceSignalSignsRequest checks that the recipient and opaque payload
// are covered by the peer signature and that the public key matches its ID.
func TestSendVoiceSignalSignsRequest(t *testing.T) {
	sender, _ := protocol.NewPeerIdentity()
	recipient, _ := protocol.NewPeerIdentity()
	communityID := strings.Repeat("a", 64)
	callID := strings.Repeat("d", 32)
	ciphertext := []byte("opaque-ciphertext")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/voice/signal" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var req struct {
			CommunityID string `json:"community_id"`
			From        string `json:"from"`
			To          string `json:"to"`
			Payload     string `json:"payload"`
			Timestamp   int64  `json:"timestamp"`
			Signature   string `json:"signature"`
			PublicKey   string `json:"public_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		signature, sigErr := base64.StdEncoding.DecodeString(req.Signature)
		publicKey, keyErr := base64.StdEncoding.DecodeString(req.PublicKey)
		wantPayload := callID + ".pm." + base64.StdEncoding.EncodeToString(ciphertext)
		if req.CommunityID != communityID || req.From != sender.ID || req.To != recipient.ID ||
			req.Payload != wantPayload || sigErr != nil || keyErr != nil ||
			!protocol.PeerMatchesKey(publicKey, sender.ID) ||
			!protocol.Verify(publicKey, communityID, sender.ID, req.Timestamp, []byte(recipient.ID+"|"+req.Payload), signature) {
			http.Error(w, "invalid signed request", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	if err := SendVoiceSignal(server.URL, communityID, recipient.ID, protocol.VoiceScopePM, callID, ciphertext, sender); err != nil {
		t.Fatal(err)
	}
}

// TestSendVoiceSignalRejectsInvalidRouting checks that malformed requests are
// refused locally instead of reaching the server.
func TestSendVoiceSignalRejectsInvalidRouting(t *testing.T) {
	sender, _ := protocol.NewPeerIdentity()
	recipient, _ := protocol.NewPeerIdentity()
	communityID := strings.Repeat("a", 64)
	callID := strings.Repeat("d", 32)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	tests := []struct {
		name       string
		community  string
		to         string
		scope      string
		callID     string
		ciphertext []byte
		identity   *protocol.PeerIdentity
	}{
		{name: "community", community: "bad", to: recipient.ID, scope: protocol.VoiceScopePM, callID: callID, ciphertext: []byte("x"), identity: sender},
		{name: "recipient", community: communityID, to: "bad", scope: protocol.VoiceScopePM, callID: callID, ciphertext: []byte("x"), identity: sender},
		{name: "self", community: communityID, to: sender.ID, scope: protocol.VoiceScopePM, callID: callID, ciphertext: []byte("x"), identity: sender},
		{name: "scope", community: communityID, to: recipient.ID, scope: "bad", callID: callID, ciphertext: []byte("x"), identity: sender},
		{name: "room call", community: communityID, to: recipient.ID, scope: protocol.VoiceScopeRoom, callID: callID, ciphertext: []byte("x"), identity: sender},
		{name: "empty ciphertext", community: communityID, to: recipient.ID, scope: protocol.VoiceScopePM, callID: callID, identity: sender},
		{name: "nil identity", community: communityID, to: recipient.ID, scope: protocol.VoiceScopePM, callID: callID, ciphertext: []byte("x")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := SendVoiceSignal(server.URL, test.community, test.to, test.scope, test.callID, test.ciphertext, test.identity); err == nil {
				t.Fatal("invalid request was accepted")
			}
		})
	}
	if requests.Load() != 0 {
		t.Fatalf("invalid requests reached server %d times", requests.Load())
	}
}

// TestPollVoiceSignalsUsesCommunityProof checks both signatures on a sensitive
// read and decodes one bounded response array.
func TestPollVoiceSignalsUsesCommunityProof(t *testing.T) {
	identity, _ := protocol.NewPeerIdentity()
	communityID := strings.Repeat("a", 64)
	secret := "a test community secret with enough entropy"
	communityKey, err := protocol.DeriveCommunityKey(communityID, secret)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		ts, parseErr := strconv.ParseInt(q.Get("timestamp"), 10, 64)
		peerSig, peerErr := base64.StdEncoding.DecodeString(q.Get("signature"))
		communitySig, communityErr := base64.StdEncoding.DecodeString(q.Get("community_signature"))
		publicKey, keyErr := base64.StdEncoding.DecodeString(q.Get("public_key"))
		if parseErr != nil || peerErr != nil || communityErr != nil || keyErr != nil ||
			!protocol.Verify(publicKey, communityID, identity.ID, ts, []byte("voice-signal-poll"), peerSig) ||
			!protocol.VerifyCommunity(communityKey.PublicKey, communityID, identity.ID, ts, []byte("voice-signal-poll"), communitySig) {
			http.Error(w, "invalid proof", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"from":"`+identity.ID+`","payload":"opaque","ts":1}]`)
	}))
	defer server.Close()

	messages, err := PollVoiceSignals(server.URL, communityID, identity, secret)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].From != identity.ID || messages[0].Payload != "opaque" {
		t.Fatalf("unexpected messages: %+v", messages)
	}
}

// TestVoiceResponsesRejectNullAndTrailingData checks strict JSON decoding.
func TestVoiceResponsesRejectNullAndTrailingData(t *testing.T) {
	identity, _ := protocol.NewPeerIdentity()
	communityID := strings.Repeat("a", 64)
	secret := "a test community secret with enough entropy"
	for _, body := range []string{"null", "[] trailing", `{"revision":0}`} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, body)
			}))
			defer server.Close()
			if _, err := PollVoiceSignals(server.URL, communityID, identity, secret); err == nil {
				t.Fatalf("response %q was accepted", body)
			}
		})
	}
}

// TestReadVoiceResponseRejectsOversizedBody checks the bounded read helper.
func TestReadVoiceResponseRejectsOversizedBody(t *testing.T) {
	resp := &http.Response{Body: io.NopCloser(strings.NewReader("123456789"))}
	if _, err := readVoiceResponse(resp, 8); err == nil {
		t.Fatal("oversized response was accepted")
	}
}

// TestVoiceMessageEncryptionRoundTrip checks that encryption and decryption
// preserve the message while binding it to the intended community and peers.
func TestVoiceMessageEncryptionRoundTrip(t *testing.T) {
	sender, _ := protocol.NewPeerIdentity()
	recipient, _ := protocol.NewPeerIdentity()
	other, _ := protocol.NewPeerIdentity()
	communityID := strings.Repeat("a", 64)
	secret := "a test community secret with enough entropy"
	callID := strings.Repeat("d", 32)
	message := protocol.NewVoiceMessage(
		protocol.VoiceTypeOffer, communityID, protocol.VoiceScopePM,
		sender.ID, recipient.ID, callID, 7, json.RawMessage(`{"sdp":"v=0"}`),
	)
	payload, err := EncryptVoiceMessage(communityID, secret, sender, message)
	if err != nil {
		t.Fatal(err)
	}
	signal := VoiceSignal{From: sender.ID, Payload: payload, TS: time.Now().Unix()}
	decrypted, err := DecryptVoiceSignal(communityID, secret, recipient, signal)
	if err != nil {
		t.Fatal(err)
	}
	if decrypted.CommunityID != communityID || decrypted.From != sender.ID || decrypted.To != recipient.ID ||
		decrypted.Scope != protocol.VoiceScopePM || decrypted.CallID != callID || decrypted.Sequence != 7 ||
		string(decrypted.Payload) != `{"sdp":"v=0"}` {
		t.Fatalf("unexpected decrypted message: %+v", decrypted)
	}
	if _, err := DecryptVoiceSignal(communityID, secret, other, signal); err == nil {
		t.Fatal("message decrypted for the wrong recipient")
	}

	message.From = other.ID
	if _, err := EncryptVoiceMessage(communityID, secret, sender, message); err == nil {
		t.Fatal("message with a mismatched sender was encrypted")
	}
}
