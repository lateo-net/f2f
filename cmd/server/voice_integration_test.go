package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	clientapi "f2f/internal/client"
	"f2f/internal/protocol"
)

// TestVoiceClientServerRoundTrip checks the real Go client and server handlers
// together, including encrypted PM signaling and the optional room roster.
func TestVoiceClientServerRoundTrip(t *testing.T) {
	s, cid := wallChainFixture(t)
	sender, _ := protocol.NewPeerIdentity()
	recipient, _ := protocol.NewPeerIdentity()
	announcePresence(t, s, cid, sender)
	announcePresence(t, s, cid, recipient)
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/voice/signal", s.handleVoiceSignal)
	mux.HandleFunc("/v1/voice/room", s.handleVoiceRoom)
	server := httptest.NewServer(mux)
	defer server.Close()

	callID := strings.Repeat("d", 32)
	message := protocol.NewVoiceMessage(protocol.VoiceTypeOffer, cid, protocol.VoiceScopePM, sender.ID, recipient.ID, callID, 1, json.RawMessage(`{"sdp":"v=0"}`))
	payload, err := clientapi.EncryptVoiceMessage(cid, testCommunitySecret, sender, message)
	if err != nil {
		t.Fatal(err)
	}
	if err := clientapi.SendVoicePayload(server.URL, cid, recipient.ID, payload, sender); err != nil {
		t.Fatal(err)
	}
	signals, err := clientapi.PollVoiceSignals(server.URL, cid, recipient, testCommunitySecret)
	if err != nil {
		t.Fatal(err)
	}
	if len(signals) != 1 {
		t.Fatalf("polled %d signals, want 1", len(signals))
	}
	decrypted, err := clientapi.DecryptVoiceSignal(cid, testCommunitySecret, recipient, signals[0])
	if err != nil {
		t.Fatal(err)
	}
	if decrypted.From != sender.ID || decrypted.To != recipient.ID || decrypted.CallID != callID || string(decrypted.Payload) != `{"sdp":"v=0"}` {
		t.Fatalf("unexpected decrypted message: %+v", decrypted)
	}

	if _, err := clientapi.SetVoiceRoom(server.URL, cid, "join", sender); err != nil {
		t.Fatal(err)
	}
	room, err := clientapi.GetVoiceRoom(server.URL, cid, recipient, testCommunitySecret)
	if err != nil {
		t.Fatal(err)
	}
	if len(room.Members) != 1 || room.Members[0].PeerID != sender.ID {
		t.Fatalf("unexpected room roster: %+v", room)
	}
}
