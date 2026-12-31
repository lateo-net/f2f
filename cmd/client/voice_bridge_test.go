package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	clientapi "f2f/internal/client"
	"f2f/internal/protocol"
	"f2f/internal/session"
)

// voiceBridgeFixture creates a client with one current community and a local
// UI token, without starting any background goroutines.
func voiceBridgeFixture(t *testing.T, serverURL, secret string) (*Client, CommunityConfig) {
	t.Helper()
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	communityID := protocol.CommunityID("voice-test", secret)
	comm := CommunityConfig{Name: "voice-test", Secret: secret, ID: communityID}
	c.config.ServerURL = serverURL
	c.config.UIToken = "tokensecret"
	c.config.Communities = []CommunityConfig{comm}
	return c, comm
}

// TestVoiceBrowserQueueBoundsAndSequences checks replay handling, acceptance
// of out-of-order candidates, and the bounded browser event log.
func TestVoiceBrowserQueueBoundsAndSequences(t *testing.T) {
	state := voiceClientState{}
	now := time.Now()
	communityID := strings.Repeat("a", 64)
	outKey := voiceSequenceKey(communityID, "out", "from", "to", protocol.VoiceScopePM, strings.Repeat("d", 32))
	first, err := state.nextVoiceSequenceLocked(outKey, now)
	if err != nil || first != 1 {
		t.Fatalf("first sequence = %d, %v", first, err)
	}
	second, err := state.nextVoiceSequenceLocked(outKey, now)
	if err != nil || second != 2 {
		t.Fatalf("second sequence = %d, %v", second, err)
	}

	inKey := voiceSequenceKey(communityID, "in", "from", "to", protocol.VoiceScopePM, strings.Repeat("d", 32))
	if err := state.acceptVoiceSequenceLocked(inKey, 4, now); err != nil {
		t.Fatal(err)
	}
	if err := state.acceptVoiceSequenceLocked(inKey, 4, now); err == nil {
		t.Fatal("duplicate sequence was accepted")
	}
	if err := state.acceptVoiceSequenceLocked(inKey, 3, now); err != nil {
		t.Fatalf("unseen out-of-order sequence was rejected: %v", err)
	}
	if err := state.acceptVoiceSequenceLocked(inKey, 3, now); err == nil {
		t.Fatal("duplicate out-of-order sequence was accepted")
	}
	if err := state.acceptVoiceSequenceLocked(inKey, 4+voiceClientSequenceWindow+1, now); err == nil {
		t.Fatal("sequence too far ahead was accepted")
	}
	for sequence := uint64(5); sequence <= 4+voiceClientSequenceWindow; sequence++ {
		if err := state.acceptVoiceSequenceLocked(inKey, sequence, now); err != nil {
			t.Fatalf("sequence %d inside the window was rejected: %v", sequence, err)
		}
	}
	if err := state.acceptVoiceSequenceLocked(inKey, 1, now); err == nil {
		t.Fatal("sequence older than the sliding window was accepted")
	}

	message := protocol.NewVoiceMessage(protocol.VoiceTypeOffer, communityID, protocol.VoiceScopePM, "from", "to", strings.Repeat("d", 32), 1, json.RawMessage(`{"sdp":"v=0"}`))
	for i := 0; i < voiceClientQueueCap+2; i++ {
		if _, err := state.enqueueVoiceEventLocked(communityID, message); err != nil {
			t.Fatal(err)
		}
	}
	page := state.voicePageLocked(communityID, 0)
	if !page.Reset || len(page.Messages) != voiceClientQueueCap {
		t.Fatalf("reset page: reset=%v messages=%d", page.Reset, len(page.Messages))
	}
	page = state.voicePageLocked(communityID, page.Revision)
	if len(page.Messages) != 0 {
		t.Fatalf("cursor at revision returned %d messages", len(page.Messages))
	}

	original := protocol.NewVoiceMessage(protocol.VoiceTypeOffer, communityID, protocol.VoiceScopePM, "from", "to", strings.Repeat("d", 32), 1, json.RawMessage(`{"x":1}`))
	if _, err := state.enqueueVoiceEventLocked(communityID, original); err != nil {
		t.Fatal(err)
	}
	original.Payload[5] = '2'
	page = state.voicePageLocked(communityID, page.Revision)
	if len(page.Messages) != 1 || string(page.Messages[0].Message.Payload) != `{"x":1}` {
		t.Fatalf("queued payload aliases caller memory: %+v", page.Messages)
	}
}

// TestVoiceSignalSendEncryptsBrowserMessage checks that the local POST route
// ignores browser-supplied identity fields and sends a correctly signed,
// encrypted message with client-assigned sequences.
func TestVoiceSignalSendEncryptsBrowserMessage(t *testing.T) {
	secret := "a test community secret with enough entropy"
	recipient, _ := protocol.NewPeerIdentity()
	received := make(chan protocol.VoiceMessage, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/voice/signal" {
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
		callID, remainder, found := strings.Cut(req.Payload, ".")
		scope, encoded, scopeFound := strings.Cut(remainder, ".")
		ciphertext, decodeErr := base64.StdEncoding.DecodeString(encoded)
		signature, sigErr := base64.StdEncoding.DecodeString(req.Signature)
		publicKey, keyErr := base64.StdEncoding.DecodeString(req.PublicKey)
		if !found || !scopeFound || decodeErr != nil || sigErr != nil || keyErr != nil ||
			req.CommunityID != protocol.CommunityID("voice-test", secret) || req.To != recipient.ID ||
			!protocol.PeerMatchesKey(publicKey, req.From) ||
			!protocol.Verify(publicKey, req.CommunityID, req.From, req.Timestamp, []byte(req.To+"|"+req.Payload), signature) {
			http.Error(w, "invalid signed request", http.StatusUnauthorized)
			return
		}
		aad := protocol.VoiceSignalAAD(req.CommunityID, req.From, req.To, scope, callID)
		plaintext, err := session.DecryptVoiceSignal(secret, req.CommunityID, aad, ciphertext)
		if err != nil {
			http.Error(w, "decrypt failed", http.StatusBadRequest)
			return
		}
		message, err := protocol.ParseVoiceMessage(plaintext)
		if err != nil || message.From != req.From || message.To != req.To || message.Scope != scope || message.CallID != callID {
			http.Error(w, "routing mismatch", http.StatusBadRequest)
			return
		}
		received <- message
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	c, comm := voiceBridgeFixture(t, server.URL, secret)
	callID := strings.Repeat("d", 32)
	body := map[string]any{
		"community_id": comm.ID,
		"to":           recipient.ID,
		"scope":        protocol.VoiceScopePM,
		"call_id":      callID,
		"type":         protocol.VoiceTypeOffer,
		"payload":      json.RawMessage(`{"sdp":"v=0"}`),
		"from":         "browser-cannot-choose-this",
		"sequence":     999,
	}
	raw, _ := json.Marshal(body)
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/voice/signals?token=tokensecret", bytes.NewReader(raw))
		rec := httptest.NewRecorder()
		c.handleUI(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("send %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
		select {
		case message := <-received:
			if message.Sequence != uint64(i+1) || message.From != c.identity.ID || message.To != recipient.ID {
				t.Fatalf("message %d: %+v", i+1, message)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("server did not receive encrypted message")
		}
	}
}

// TestVoicePollDecryptsAndPublishes checks the complete receive path from a
// signed server response through decryption to the local cursor API.
func TestVoicePollDecryptsAndPublishes(t *testing.T) {
	secret := "a test community secret with enough entropy"
	c, comm := voiceBridgeFixture(t, "", secret)
	remote, _ := protocol.NewPeerIdentity()
	callID := strings.Repeat("d", 32)
	message := protocol.NewVoiceMessage(protocol.VoiceTypeOffer, comm.ID, protocol.VoiceScopePM, remote.ID, c.identity.ID, callID, 1, json.RawMessage(`{"sdp":"v=0"}`))
	payload, err := clientapi.EncryptVoiceMessage(comm.ID, secret, remote, message)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/voice/signal" || r.URL.Query().Get("community_signature") == "" {
			http.Error(w, "invalid proof", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]clientapi.VoiceSignal{{From: remote.ID, Payload: payload, TS: time.Now().Unix()}})
	}))
	defer server.Close()
	c.config.ServerURL = server.URL
	c.setVoiceMetadata(protocol.VoiceMetadataClient)

	c.pollVoiceCommunityForConfig(comm, server.URL, c.configGeneration)
	// A replay of the same server response must not create a second event.
	c.pollVoiceCommunityForConfig(comm, server.URL, c.configGeneration)

	req := httptest.NewRequest(http.MethodGet, "/voice/signals?community="+comm.ID+"&after=0&token=tokensecret", nil)
	rec := httptest.NewRecorder()
	c.handleUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("local page: %d %s", rec.Code, rec.Body.String())
	}
	var page voiceBrowserSignalPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Message.From != remote.ID || page.Messages[0].Message.To != c.identity.ID {
		t.Fatalf("unexpected local page: %+v", page)
	}
}

// TestVoiceRoomRouteHonorsMetadataMode checks cached roster reads and the
// client-only fail-closed behavior.
func TestVoiceRoomRouteHonorsMetadataMode(t *testing.T) {
	secret := "a test community secret with enough entropy"
	c, comm := voiceBridgeFixture(t, "", secret)
	peer, _ := protocol.NewPeerIdentity()
	c.setVoiceMetadata(protocol.VoiceMetadataHybrid)
	c.acceptVoiceRoom(comm, "", c.configGeneration, clientapi.VoiceRoom{
		Revision: 3,
		Members:  []clientapi.VoiceRoomMember{{PeerID: peer.ID, Joined: 1}},
	})
	c.setVoiceMetadata(protocol.VoiceMetadataClient)
	req := httptest.NewRequest(http.MethodGet, "/voice/room?community="+comm.ID+"&token=tokensecret", nil)
	rec := httptest.NewRecorder()
	c.handleUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("client-only room: %d %s", rec.Code, rec.Body.String())
	}
	var local clientapi.VoiceRoom
	if err := json.Unmarshal(rec.Body.Bytes(), &local); err != nil {
		t.Fatal(err)
	}
	if len(local.Members) != 0 {
		t.Fatalf("client-only room leaked the server roster: %+v", local)
	}

	c.setVoiceMetadata(protocol.VoiceMetadataHybrid)
	rec = httptest.NewRecorder()
	c.handleUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("hybrid room: %d %s", rec.Code, rec.Body.String())
	}
	var room clientapi.VoiceRoom
	if err := json.Unmarshal(rec.Body.Bytes(), &room); err != nil {
		t.Fatal(err)
	}
	if room.Revision != 3 || len(room.Members) != 1 || room.Members[0].PeerID != peer.ID {
		t.Fatalf("unexpected room: %+v", room)
	}
}

// TestVoiceSpeakingIsLocalOnly checks that the browser cannot publish a
// speaking message and that an incoming speaking message is dropped.
func TestVoiceSpeakingIsLocalOnly(t *testing.T) {
	secret := "a test community secret with enough entropy"
	c, comm := voiceBridgeFixture(t, "http://127.0.0.1:1", secret)
	recipient, _ := protocol.NewPeerIdentity()
	body, _ := json.Marshal(map[string]any{
		"community_id": comm.ID,
		"to":           recipient.ID,
		"scope":        protocol.VoiceScopePM,
		"call_id":      strings.Repeat("d", 32),
		"type":         protocol.VoiceTypeSpeaking,
		"payload":      json.RawMessage(`{"speaking":true}`),
	})
	req := httptest.NewRequest(http.MethodPost, "/voice/signals?token=tokensecret", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	c.handleUI(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("speaking send: %d %s", rec.Code, rec.Body.String())
	}

	remote, _ := protocol.NewPeerIdentity()
	message := protocol.NewVoiceMessage(protocol.VoiceTypeSpeaking, comm.ID, protocol.VoiceScopePM, remote.ID, c.identity.ID, strings.Repeat("d", 32), 1, json.RawMessage(`{"speaking":true}`))
	c.acceptVoiceMessage(comm, c.config.ServerURL, c.configGeneration, message)
	c.voice.mu.RLock()
	pending := len(c.voice.pending[comm.ID])
	c.voice.mu.RUnlock()
	if pending != 0 {
		t.Fatalf("speaking message reached the browser queue: %d", pending)
	}
}

// TestDirectVoiceFrameDecryptsWithoutMailbox checks that a direct VOICE frame
// is accepted from the named session and ignored when no session is attached.
func TestDirectVoiceFrameDecryptsWithoutMailbox(t *testing.T) {
	secret := "a test community secret with enough entropy"
	c, comm := voiceBridgeFixture(t, "", secret)
	remote, _ := protocol.NewPeerIdentity()
	c.peers[comm.ID] = []PeerView{{PeerID: remote.ID}}
	callID := strings.Repeat("d", 32)
	message := protocol.NewVoiceMessage(protocol.VoiceTypeOffer, comm.ID, protocol.VoiceScopePM, remote.ID, c.identity.ID, callID, 1, json.RawMessage(`{"sdp":"v=0"}`))
	payload, err := clientapi.EncryptVoiceMessage(comm.ID, secret, remote, message)
	if err != nil {
		t.Fatal(err)
	}
	c.handleDirectVoiceFrame(remote.ID, comm.ID, []byte(payload), nil)
	c.voice.mu.RLock()
	pending := len(c.voice.pending[comm.ID])
	c.voice.mu.RUnlock()
	if pending != 0 {
		t.Fatal("VOICE frame without a direct session was accepted")
	}

	sec := &session.SecureConn{}
	c.mu.Lock()
	c.conns[remote.ID] = sec
	c.linkCommunity[remote.ID] = comm.ID
	c.mu.Unlock()
	c.handleDirectVoiceFrame(remote.ID, comm.ID, []byte(payload), sec)
	c.voice.mu.RLock()
	pending = len(c.voice.pending[comm.ID])
	got := c.voice.pending[comm.ID]
	c.voice.mu.RUnlock()
	if pending != 1 || got[0].Message.From != remote.ID || string(got[0].Message.Payload) != `{"sdp":"v=0"}` {
		t.Fatalf("direct VOICE frame was not published: %+v", got)
	}
}

// TestLocalVoiceRoomJoinCapsMembers checks the client-mode roster stays local
// and refuses a ninth participant.
func TestLocalVoiceRoomJoinCapsMembers(t *testing.T) {
	secret := "a test community secret with enough entropy"
	c, comm := voiceBridgeFixture(t, "", secret)
	c.setVoiceMetadata(protocol.VoiceMetadataClient)
	body, _ := json.Marshal(map[string]string{"community_id": comm.ID, "action": "join"})
	req := httptest.NewRequest(http.MethodPost, "/voice/room?token=tokensecret", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	c.handleUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("local join: %d %s", rec.Code, rec.Body.String())
	}
	c.voice.mu.Lock()
	for i := 0; i < protocol.VoiceRoomMaxMembers-1; i++ {
		peer := strings.Repeat(fmt.Sprintf("%x", i+1), 64)[:64]
		if _, err := c.voice.setLocalVoiceMemberLocked(comm.ID, peer, true); err != nil {
			c.voice.mu.Unlock()
			t.Fatal(err)
		}
	}
	_, err := c.voice.setLocalVoiceMemberLocked(comm.ID, strings.Repeat("f", 64), true)
	c.voice.mu.Unlock()
	if err == nil {
		t.Fatal("ninth local room member was accepted")
	}
}
