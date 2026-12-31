package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// testVoiceMessage returns a valid PM message for focused validation tests.
func testVoiceMessage() VoiceMessage {
	return VoiceMessage{
		Version:     VoiceVersion,
		Type:        VoiceTypeOffer,
		CommunityID: strings.Repeat("a", 64),
		Scope:       VoiceScopePM,
		From:        strings.Repeat("b", 64),
		To:          strings.Repeat("c", 64),
		CallID:      strings.Repeat("d", 32),
		Sequence:    1,
		IssuedAt:    time.Now().Unix(),
		Payload:     json.RawMessage(`{"sdp":"v=0"}`),
	}
}

// TestVoiceMessageValidation covers routing and payload invariants.
func TestVoiceMessageValidation(t *testing.T) {
	message := testVoiceMessage()
	if err := message.Validate(); err != nil {
		t.Fatalf("valid message rejected: %v", err)
	}
	if err := message.ValidateFresh(time.Now()); err != nil {
		t.Fatalf("fresh message rejected: %v", err)
	}

	message.To = message.From
	if err := message.Validate(); err == nil {
		t.Fatal("same sender and recipient accepted")
	}
	message = testVoiceMessage()
	message.Scope = VoiceScopeRoom
	if err := message.Validate(); err == nil {
		t.Fatal("PM call id accepted for a room")
	}
	message = testVoiceMessage()
	message.CallID = "not-a-call-id"
	if err := message.Validate(); err == nil {
		t.Fatal("malformed call id accepted")
	}
	message = testVoiceMessage()
	message.Payload = json.RawMessage(`{"sdp":`)
	if err := message.Validate(); err == nil {
		t.Fatal("invalid payload JSON accepted")
	}
}

// TestVoiceRoomCallIDIsStable checks deterministic room scoping.
func TestVoiceRoomCallIDIsStable(t *testing.T) {
	communityID := strings.Repeat("a", 64)
	first := VoiceRoomCallID(communityID)
	if first != VoiceRoomCallID(communityID) || len(first) != VoiceCallIDBytes*2 {
		t.Fatalf("room call id is not stable and 16 bytes: %q", first)
	}
	message := testVoiceMessage()
	message.Scope = VoiceScopeRoom
	message.CallID = first
	if err := message.Validate(); err != nil {
		t.Fatalf("valid room message rejected: %v", err)
	}
}

// TestVoiceMessageFreshnessRejectsStaleMessages checks the clock boundary.
func TestVoiceMessageFreshnessRejectsStaleMessages(t *testing.T) {
	message := testVoiceMessage()
	now := time.Unix(1000, 0)
	message.IssuedAt = now.Unix() - 301
	if err := message.ValidateFresh(now); err == nil {
		t.Fatal("stale message accepted")
	}
	message.IssuedAt = now.Unix() + 61
	if err := message.ValidateFresh(now); err == nil {
		t.Fatal("message from the future accepted")
	}
}

// TestParseVoiceMessageRejectsOversizedInput checks the encoded size bound.
func TestParseVoiceMessageRejectsOversizedInput(t *testing.T) {
	if _, err := ParseVoiceMessage(make([]byte, VoiceMaxMessageBytes+1)); err == nil {
		t.Fatal("oversized message accepted")
	}
}

// TestVoiceProtocolCapsAreBounded checks the mesh and mailbox limits chosen
// for signaling bursts without unbounded server or browser state.
func TestVoiceProtocolCapsAreBounded(t *testing.T) {
	if VoiceRoomMaxMembers != 8 || VoiceSignalQueueCap != 64 {
		t.Fatalf("voice caps room=%d queue=%d", VoiceRoomMaxMembers, VoiceSignalQueueCap)
	}
}
