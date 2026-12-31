package protocol

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

const (
	// VoiceVersion is the only voice signaling version accepted by this client.
	VoiceVersion = 1
	// VoiceScopePM identifies a private, two-party call.
	VoiceScopePM = "pm"
	// VoiceScopeRoom identifies a community room call.
	VoiceScopeRoom = "room"

	// Voice message types used by the PM and room state machines.
	VoiceTypeCall     = "call"
	VoiceTypeAccept   = "accept"
	VoiceTypeReject   = "reject"
	VoiceTypeCancel   = "cancel"
	VoiceTypeOffer    = "offer"
	VoiceTypeAnswer   = "answer"
	VoiceTypeICE      = "ice"
	VoiceTypeBye      = "bye"
	VoiceTypeSpeaking = "speaking"
	VoiceTypeJoin     = "join"
	VoiceTypeLeave    = "leave"

	// Voice metadata modes control whether the server keeps a room roster.
	VoiceMetadataClient = "client"
	VoiceMetadataHybrid = "hybrid"
	VoiceMetadataServer = "server"

	// VoiceCallIDBytes is the size of a random PM connection identifier.
	VoiceCallIDBytes = 16
	// VoiceRoomMaxMembers caps a room mesh. Eight keeps each participant
	// within seven peer connections while the community itself may be larger.
	VoiceRoomMaxMembers = 8
	// VoiceSignalQueueCap bounds one recipient's pending signaling mailbox.
	// Sixty-four holds a room join burst of ICE candidates between two polls.
	VoiceSignalQueueCap = 64
	// VoiceMaxPayloadBytes bounds one decrypted signaling payload.
	VoiceMaxPayloadBytes = 64 << 10
	// VoiceMaxMessageBytes bounds the encoded JSON message before decryption.
	VoiceMaxMessageBytes = 128 << 10
)

// VoiceMessage is the encrypted, community-scoped voice control message.
// Payload is intentionally opaque to the protocol package; the browser and the
// client state machine validate its type-specific shape.
type VoiceMessage struct {
	Version     int             `json:"version"`
	Type        string          `json:"type"`
	CommunityID string          `json:"community_id"`
	Scope       string          `json:"scope"`
	From        string          `json:"from"`
	To          string          `json:"to"`
	CallID      string          `json:"call_id"`
	Sequence    uint64          `json:"sequence"`
	IssuedAt    int64           `json:"issued_at"`
	Payload     json.RawMessage `json:"payload,omitempty"`
}

// NewVoiceCallID returns a random identifier for one PM connection.
func NewVoiceCallID() (string, error) {
	var id [VoiceCallIDBytes]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", fmt.Errorf("voice call id: %w", err)
	}
	return hex.EncodeToString(id[:]), nil
}

// VoiceRoomCallID returns the stable identifier shared by all members of one
// community room. It is derived from public community metadata, not a secret.
func VoiceRoomCallID(communityID string) string {
	sum := sha256.Sum256([]byte("f2f-voice-room-v1\x00" + communityID))
	return hex.EncodeToString(sum[:VoiceCallIDBytes])
}

// VoiceSignalAAD returns the authenticated associated data binding a message
// to its complete routing context. Identifiers cannot contain the separator.
func VoiceSignalAAD(communityID, from, to, scope, callID string) []byte {
	return []byte(communityID + "|" + from + "|" + to + "|" + scope + "|" + callID)
}

// ValidVoiceMetadataMode reports whether a server roster mode is known.
func ValidVoiceMetadataMode(mode string) bool {
	return mode == VoiceMetadataClient || mode == VoiceMetadataHybrid || mode == VoiceMetadataServer
}

// NewVoiceMessage builds one message with the current version and timestamp.
// The caller is responsible for choosing a fresh sequence and validating the
// type-specific payload before sending it.
func NewVoiceMessage(typ, communityID, scope, from, to, callID string, sequence uint64, payload json.RawMessage) VoiceMessage {
	return VoiceMessage{
		Version:     VoiceVersion,
		Type:        typ,
		CommunityID: communityID,
		Scope:       scope,
		From:        from,
		To:          to,
		CallID:      callID,
		Sequence:    sequence,
		IssuedAt:    time.Now().Unix(),
		Payload:     payload,
	}
}

// Validate checks the structural and routing invariants of a voice message.
// Freshness is deliberately separate so a recipient can apply its own clock
// policy after authenticating the message.
func (m VoiceMessage) Validate() error {
	if m.Version != VoiceVersion {
		return fmt.Errorf("unsupported voice version")
	}
	if !validVoiceType(m.Type) {
		return fmt.Errorf("invalid voice message type")
	}
	if !ValidCommunityID(m.CommunityID) {
		return fmt.Errorf("invalid voice community id")
	}
	if m.Scope != VoiceScopePM && m.Scope != VoiceScopeRoom {
		return fmt.Errorf("invalid voice scope")
	}
	if !ValidPeerIDHash(m.From) || !ValidPeerIDHash(m.To) || m.From == m.To {
		return fmt.Errorf("invalid voice peers")
	}
	if !validVoiceCallID(m.CallID) {
		return fmt.Errorf("invalid voice call id")
	}
	if m.Scope == VoiceScopeRoom && m.CallID != VoiceRoomCallID(m.CommunityID) {
		return fmt.Errorf("room call id does not match community")
	}
	if m.Sequence == 0 || m.IssuedAt <= 0 {
		return fmt.Errorf("invalid voice sequence or timestamp")
	}
	if len(m.Payload) > VoiceMaxPayloadBytes {
		return fmt.Errorf("voice payload too large")
	}
	if len(m.Payload) != 0 && !json.Valid(m.Payload) {
		return fmt.Errorf("invalid voice payload JSON")
	}
	return nil
}

// ValidateFresh rejects messages outside the same asymmetric clock window used
// by the rest of the f2f protocol. It must be called after structural checks.
func (m VoiceMessage) ValidateFresh(now time.Time) error {
	age := now.Unix() - m.IssuedAt
	if age > 300 || age < -60 {
		return fmt.Errorf("voice message timestamp outside freshness window")
	}
	return nil
}

// ParseVoiceMessage decodes and structurally validates one encoded message.
func ParseVoiceMessage(raw []byte) (VoiceMessage, error) {
	var message VoiceMessage
	if len(raw) == 0 || len(raw) > VoiceMaxMessageBytes {
		return VoiceMessage{}, fmt.Errorf("invalid voice message size")
	}
	if err := json.Unmarshal(raw, &message); err != nil {
		return VoiceMessage{}, fmt.Errorf("invalid voice message JSON: %w", err)
	}
	if err := message.Validate(); err != nil {
		return VoiceMessage{}, err
	}
	return message, nil
}

// MarshalVoiceMessage encodes one voice message after checking its structure.
func MarshalVoiceMessage(message VoiceMessage) ([]byte, error) {
	if err := message.Validate(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("encode voice message: %w", err)
	}
	if len(raw) > VoiceMaxMessageBytes {
		return nil, fmt.Errorf("encoded voice message too large")
	}
	return raw, nil
}

func validVoiceType(typ string) bool {
	switch typ {
	case VoiceTypeCall, VoiceTypeAccept, VoiceTypeReject, VoiceTypeCancel,
		VoiceTypeOffer, VoiceTypeAnswer, VoiceTypeICE, VoiceTypeBye,
		VoiceTypeSpeaking, VoiceTypeJoin, VoiceTypeLeave:
		return true
	default:
		return false
	}
}

// ValidVoiceCallID reports whether id is a canonical 16-byte hex call ID.
func ValidVoiceCallID(id string) bool {
	return validVoiceCallID(id)
}

func validVoiceCallID(id string) bool {
	if len(id) != VoiceCallIDBytes*2 {
		return false
	}
	decoded, err := hex.DecodeString(id)
	if err != nil || len(decoded) != VoiceCallIDBytes {
		return false
	}
	return hex.EncodeToString(decoded) == id
}
