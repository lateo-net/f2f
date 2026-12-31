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

// postVoiceSignal sends one signed opaque voice signal to the handler.
func postVoiceSignal(s *Server, body map[string]any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	s.handleVoiceSignal(rec, httptest.NewRequest(http.MethodPost, "/v1/voice/signal", bytes.NewReader(raw)))
	return rec
}

// voiceSignalBody builds a correctly signed request for two present peers.
func voiceSignalBody(cid string, sender, recipient *protocol.PeerIdentity, payload string) map[string]any {
	ts := time.Now().Unix()
	return map[string]any{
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
}

// postVoiceRoom sends one signed room join or leave action.
func postVoiceRoom(s *Server, cid string, id *protocol.PeerIdentity, action string) *httptest.ResponseRecorder {
	ts := time.Now().Unix()
	body := map[string]any{
		"community_id": cid,
		"peer_id":      id.ID,
		"action":       action,
		"timestamp":    ts,
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
		"signature": base64.StdEncoding.EncodeToString(
			id.Sign(cid, id.ID, ts, []byte(action)),
		),
	}
	raw, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	s.handleVoiceRoom(rec, httptest.NewRequest(http.MethodPost, "/v1/voice/room", bytes.NewReader(raw)))
	return rec
}

// TestVoiceSignalQueuesAndDeduplicates checks routing and exact replay handling.
func TestVoiceSignalQueuesAndDeduplicates(t *testing.T) {
	s, cid := wallChainFixture(t)
	sender, _ := protocol.NewPeerIdentity()
	recipient, _ := protocol.NewPeerIdentity()
	announcePresence(t, s, cid, sender)
	announcePresence(t, s, cid, recipient)
	body := voiceSignalBody(cid, sender, recipient, "dddddddddddddddddddddddddddddddd.pm.ZGF0YQ==")
	if rec := postVoiceSignal(s, body); rec.Code != http.StatusNoContent {
		t.Fatalf("first signal: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postVoiceSignal(s, body); rec.Code != http.StatusNoContent {
		t.Fatalf("replay: %d %s", rec.Code, rec.Body.String())
	}
	canonicalSignature := body["signature"].(string)
	body["signature"] = canonicalSignature[:4] + "\n" + canonicalSignature[4:]
	if rec := postVoiceSignal(s, body); rec.Code != http.StatusNoContent {
		t.Fatalf("base64 replay: %d %s", rec.Code, rec.Body.String())
	}
	body["signature"] = canonicalSignature
	c := s.existingCommunity(cid)
	c.mu.RLock()
	queued := len(c.voiceSignals[recipient.ID])
	c.mu.RUnlock()
	if queued != 1 {
		t.Fatalf("queued voice signals = %d, want 1", queued)
	}

	body["to"] = sender.ID
	if rec := postVoiceSignal(s, body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("retargeted signal: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.RLock()
	queued = len(c.voiceSignals[recipient.ID]) + len(c.voiceSignals[sender.ID])
	c.mu.RUnlock()
	if queued != 1 {
		t.Fatalf("retargeting changed queues: %d", queued)
	}
}

// TestVoiceSignalReadRequiresProof checks that a peer signature alone cannot
// drain the voice inbox or disturb text signals.
func TestVoiceSignalReadRequiresProof(t *testing.T) {
	s, cid := wallChainFixture(t)
	sender, _ := protocol.NewPeerIdentity()
	recipient, _ := protocol.NewPeerIdentity()
	announcePresence(t, s, cid, sender)
	announcePresence(t, s, cid, recipient)
	body := voiceSignalBody(cid, sender, recipient, "dddddddddddddddddddddddddddddddd.pm.ZGF0YQ==")
	if rec := postVoiceSignal(s, body); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Body.String())
	}
	c := s.existingCommunity(cid)
	c.mu.Lock()
	c.signals[recipient.ID] = []SignalMsg{{From: sender.ID, Payload: "text", TS: time.Now().Unix()}}
	c.mu.Unlock()

	missing := signedSensitiveReadQuery(cid, recipient, "voice-signal-poll", "")
	rec := httptest.NewRecorder()
	s.handleVoiceSignal(rec, httptest.NewRequest(http.MethodGet, "/v1/voice/signal?"+missing.Encode(), nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing proof: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.RLock()
	voiceQueued := len(c.voiceSignals[recipient.ID])
	textQueued := len(c.signals[recipient.ID])
	c.mu.RUnlock()
	if voiceQueued != 1 || textQueued != 1 {
		t.Fatalf("rejected read changed queues: voice=%d text=%d", voiceQueued, textQueued)
	}

	valid := signedSensitiveReadQuery(cid, recipient, "voice-signal-poll", "voice-signal-poll")
	rec = httptest.NewRecorder()
	s.handleVoiceSignal(rec, httptest.NewRequest(http.MethodGet, "/v1/voice/signal?"+valid.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("valid read: %d %s", rec.Code, rec.Body.String())
	}
	c.mu.RLock()
	voiceQueued = len(c.voiceSignals[recipient.ID])
	textQueued = len(c.signals[recipient.ID])
	c.mu.RUnlock()
	if voiceQueued != 0 || textQueued != 1 {
		t.Fatalf("read affected wrong queue: voice=%d text=%d", voiceQueued, textQueued)
	}
}

// TestVoiceSignalQueueRefusesOverflow checks that live messages are not evicted.
func TestVoiceSignalQueueRefusesOverflow(t *testing.T) {
	s, cid := wallChainFixture(t)
	sender, _ := protocol.NewPeerIdentity()
	recipient, _ := protocol.NewPeerIdentity()
	announcePresence(t, s, cid, sender)
	announcePresence(t, s, cid, recipient)
	c := s.existingCommunity(cid)
	c.mu.Lock()
	for i := 0; i < voiceSignalQueueCap; i++ {
		c.voiceSignals[recipient.ID] = append(c.voiceSignals[recipient.ID], SignalMsg{From: sender.ID, Payload: "old", TS: time.Now().Unix()})
	}
	c.mu.Unlock()
	if rec := postVoiceSignal(s, voiceSignalBody(cid, sender, recipient, "dddddddddddddddddddddddddddddddd.pm.ZGF0YQ==")); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("overflow status = %d, want 429", rec.Code)
	}
	c.mu.RLock()
	queued := len(c.voiceSignals[recipient.ID])
	c.mu.RUnlock()
	if queued != voiceSignalQueueCap {
		t.Fatalf("queue length changed to %d", queued)
	}
}

// TestVoiceRoomJoinIsIdempotent checks repeated joins and a later leave.
func TestVoiceRoomJoinIsIdempotent(t *testing.T) {
	s, cid := wallChainFixture(t)
	first, _ := protocol.NewPeerIdentity()
	second, _ := protocol.NewPeerIdentity()
	announcePresence(t, s, cid, first)
	announcePresence(t, s, cid, second)
	if rec := postVoiceRoom(s, cid, first, "join"); rec.Code != http.StatusOK {
		t.Fatalf("first join: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postVoiceRoom(s, cid, first, "join"); rec.Code != http.StatusOK {
		t.Fatalf("idempotent join: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postVoiceRoom(s, cid, second, "join"); rec.Code != http.StatusOK {
		t.Fatalf("second join: %d %s", rec.Code, rec.Body.String())
	}
	c := s.existingCommunity(cid)
	c.mu.RLock()
	revision := c.voiceRoomRev
	members := len(c.voiceRoom)
	c.mu.RUnlock()
	if members != 2 || revision != 2 {
		t.Fatalf("roster members=%d revision=%d, want 2 and 2", members, revision)
	}
	if rec := postVoiceRoom(s, cid, second, "leave"); rec.Code != http.StatusOK {
		t.Fatalf("leave: %d %s", rec.Code, rec.Body.String())
	}
}

// TestVoiceRoomClientModeDisablesServerRoster checks fail-closed metadata mode.
func TestVoiceRoomClientModeDisablesServerRoster(t *testing.T) {
	s, _ := wallChainFixture(t)
	s.voiceRoomMetadata = protocol.VoiceMetadataClient
	rec := httptest.NewRecorder()
	s.handleVoiceRoom(rec, httptest.NewRequest(http.MethodGet, "/v1/voice/room", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("client-only room route: %d, want 404", rec.Code)
	}
}

// TestVoiceSignalFreshSignatureIsNotReplay checks that a new signed request is
// not suppressed merely because its opaque ciphertext is unchanged.
func TestVoiceSignalFreshSignatureIsNotReplay(t *testing.T) {
	s, cid := wallChainFixture(t)
	sender, _ := protocol.NewPeerIdentity()
	recipient, _ := protocol.NewPeerIdentity()
	announcePresence(t, s, cid, sender)
	announcePresence(t, s, cid, recipient)
	payload := "dddddddddddddddddddddddddddddddd.pm.ZGF0YQ=="
	body := voiceSignalBody(cid, sender, recipient, payload)
	if rec := postVoiceSignal(s, body); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Body.String())
	}
	fresh := voiceSignalBody(cid, sender, recipient, payload)
	timestamp := body["timestamp"].(int64) + 1
	fresh["timestamp"] = timestamp
	fresh["signature"] = base64.StdEncoding.EncodeToString(
		sender.Sign(cid, sender.ID, timestamp, []byte(recipient.ID+"|"+payload)),
	)
	if rec := postVoiceSignal(s, fresh); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Body.String())
	}
	c := s.existingCommunity(cid)
	c.mu.RLock()
	queued := len(c.voiceSignals[recipient.ID])
	c.mu.RUnlock()
	if queued != 2 {
		t.Fatalf("fresh signed request queued %d messages, want 2", queued)
	}
}

// TestRemoveVoicePeerPurgesBothDirections checks that departure revokes queued
// messages, replay entries, and roster state without touching other peers.
func TestRemoveVoicePeerPurgesBothDirections(t *testing.T) {
	s, cid := wallChainFixture(t)
	departing, _ := protocol.NewPeerIdentity()
	recipient, _ := protocol.NewPeerIdentity()
	other, _ := protocol.NewPeerIdentity()
	announcePresence(t, s, cid, departing)
	c := s.existingCommunity(cid)
	now := time.Now()
	c.voiceSignals[recipient.ID] = []SignalMsg{
		{From: departing.ID, Payload: "remove", TS: now.Unix()},
		{From: other.ID, Payload: "keep", TS: now.Unix()},
	}
	c.voiceSignals[departing.ID] = []SignalMsg{
		{From: departing.ID, Payload: "remove", TS: now.Unix()},
		{From: recipient.ID, Payload: "keep", TS: now.Unix()},
	}
	c.voiceSeen["voice\x00"+departing.ID+"\x00"+recipient.ID+"\x00"+"1"+"\x00"+"sig"] = now
	c.voiceSeen["voice\x00"+other.ID+"\x00"+recipient.ID+"\x00"+"1"+"\x00"+"sig"] = now
	c.voiceRoom[departing.ID] = now.Unix()
	c.voiceRoom[recipient.ID] = now.Unix()
	c.voiceRoomRev = 2

	removeVoicePeerLocked(c, departing.ID)

	if got := len(c.voiceSignals[recipient.ID]); got != 1 || c.voiceSignals[recipient.ID][0].From != other.ID {
		t.Fatalf("recipient queue after revocation: %+v", c.voiceSignals[recipient.ID])
	}
	if got := len(c.voiceSignals[departing.ID]); got != 1 || c.voiceSignals[departing.ID][0].From != recipient.ID {
		t.Fatalf("departing inbox after revocation: %+v", c.voiceSignals[departing.ID])
	}
	if _, ok := c.voiceRoom[departing.ID]; ok {
		t.Fatal("departing peer remains in room roster")
	}
	if _, ok := c.voiceRoom[recipient.ID]; !ok || c.voiceRoomRev != 3 {
		t.Fatalf("unrelated roster state changed: members=%+v revision=%d", c.voiceRoom, c.voiceRoomRev)
	}
	if len(c.voiceSeen) != 1 {
		t.Fatalf("replay entries after revocation: %+v", c.voiceSeen)
	}
}

// TestVoiceSignalPollReplayDoesNotDrain checks that a captured inbox read
// cannot clear messages that arrived after the first successful poll.
func TestVoiceSignalPollReplayDoesNotDrain(t *testing.T) {
	s, cid := wallChainFixture(t)
	sender, _ := protocol.NewPeerIdentity()
	recipient, _ := protocol.NewPeerIdentity()
	announcePresence(t, s, cid, sender)
	announcePresence(t, s, cid, recipient)
	if rec := postVoiceSignal(s, voiceSignalBody(cid, sender, recipient, "dddddddddddddddddddddddddddddddd.pm.ZGF0YQ==")); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Body.String())
	}
	query := signedSensitiveReadQuery(cid, recipient, "voice-signal-poll", "voice-signal-poll")
	rec := httptest.NewRecorder()
	s.handleVoiceSignal(rec, httptest.NewRequest(http.MethodGet, "/v1/voice/signal?"+query.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("first poll: %d %s", rec.Code, rec.Body.String())
	}
	later := voiceSignalBody(cid, sender, recipient, "dddddddddddddddddddddddddddddddd.pm.bGF0ZXI=")
	if rec := postVoiceSignal(s, later); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleVoiceSignal(rec, httptest.NewRequest(http.MethodGet, "/v1/voice/signal?"+query.Encode(), nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("replayed poll: %d %s", rec.Code, rec.Body.String())
	}
	c := s.existingCommunity(cid)
	c.mu.RLock()
	queued := len(c.voiceSignals[recipient.ID])
	c.mu.RUnlock()
	if queued != 1 {
		t.Fatalf("replayed poll drained later messages: %d", queued)
	}
}

// TestVoiceRoomCapsMeshMembers checks the eight-member room ceiling even when
// the community itself still has spare admission slots.
func TestVoiceRoomCapsMeshMembers(t *testing.T) {
	s, cid := wallChainFixture(t)
	s.maxClients = 16
	var members []*protocol.PeerIdentity
	for i := 0; i < protocol.VoiceRoomMaxMembers; i++ {
		id, _ := protocol.NewPeerIdentity()
		announcePresence(t, s, cid, id)
		if rec := postVoiceRoom(s, cid, id, "join"); rec.Code != http.StatusOK {
			t.Fatalf("join %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
		members = append(members, id)
	}
	extra, _ := protocol.NewPeerIdentity()
	announcePresence(t, s, cid, extra)
	if rec := postVoiceRoom(s, cid, extra, "join"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("ninth join: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postVoiceRoom(s, cid, members[0], "leave"); rec.Code != http.StatusOK {
		t.Fatalf("leave: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postVoiceRoom(s, cid, extra, "join"); rec.Code != http.StatusOK {
		t.Fatalf("join after leave: %d %s", rec.Code, rec.Body.String())
	}
}
