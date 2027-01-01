package client

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/session"
)

const (
	// maxVoiceSignalResponseBytes bounds one drained inbox, including JSON
	// escaping and metadata around the opaque ciphertext.
	maxVoiceSignalResponseBytes = 16 << 20
	// maxVoiceRoomResponseBytes bounds one revisioned roster snapshot.
	maxVoiceRoomResponseBytes = 64 << 10
	// maxVoiceErrorBodyBytes keeps diagnostics bounded on failed requests.
	maxVoiceErrorBodyBytes = 512
	// maxVoiceTranscriptResponseBytes bounds the transcript JSON returned by the server.
	maxVoiceTranscriptResponseBytes = 1 << 20
	// voiceTranscribeTimeout covers upload and the server-side speech model.
	// It stays above the server wait so a long recording can finish.
	voiceTranscribeTimeout = 64 * time.Minute
)

// voiceTranscribeClient waits for one session transcription. The short shared
// client would cut that wait off after 16 seconds.
var voiceTranscribeClient = &http.Client{
	Timeout:   voiceTranscribeTimeout,
	Transport: httpClient.Transport,
}

// VoiceSignal is one opaque voice control message returned by the server.
type VoiceSignal struct {
	From    string `json:"from"`
	Payload string `json:"payload"`
	TS      int64  `json:"ts"`
}

// VoiceRoomMember is one member of the optional server-side room roster.
type VoiceRoomMember struct {
	PeerID string `json:"peer_id"`
	Joined int64  `json:"joined_at"`
}

// VoiceRoom is a revisioned snapshot of the optional room roster.
type VoiceRoom struct {
	Revision uint64            `json:"revision"`
	Members  []VoiceRoomMember `json:"members,omitempty"`
}

// validVoiceIdentity checks the community and the relationship between the
// claimed peer identifier and its Ed25519 public key before any request is sent.
func validVoiceIdentity(communityID string, id *protocol.PeerIdentity) bool {
	return id != nil && protocol.ValidCommunityID(communityID) &&
		protocol.ValidPeerIDHash(id.ID) && protocol.PeerMatchesKey(id.PublicKey, id.ID)
}

// voiceEndpoint builds one server endpoint without allowing a trailing slash,
// userinfo, query, or fragment to change the request target.
func voiceEndpoint(serverURL, path string) (*url.URL, error) {
	base := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if base == "" {
		return nil, fmt.Errorf("voice server URL is required")
	}
	u, err := url.Parse(base + path)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("invalid voice server URL")
	}
	return u, nil
}

// readVoiceResponse reads exactly one bounded response body. A longer body is
// rejected instead of being silently truncated into a valid JSON prefix.
func readVoiceResponse(resp *http.Response, max int64) ([]byte, error) {
	if max <= 0 {
		return nil, fmt.Errorf("invalid voice response limit")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > max {
		return nil, fmt.Errorf("voice response exceeds %d bytes", max)
	}
	return raw, nil
}

// parseVoicePayload decodes the public call ID, scope, and ciphertext from one
// opaque signaling payload. Both sending and receiving use this parser so their
// routing checks cannot drift apart.
func parseVoicePayload(communityID, payload string) (callID, scope string, ciphertext []byte, err error) {
	if !protocol.ValidCommunityID(communityID) {
		return "", "", nil, fmt.Errorf("invalid voice community id")
	}
	callID, remainder, found := strings.Cut(payload, ".")
	scope, encoded, scopeFound := strings.Cut(remainder, ".")
	if !found || !scopeFound || !protocol.ValidVoiceCallID(callID) ||
		(scope != protocol.VoiceScopePM && scope != protocol.VoiceScopeRoom) ||
		(scope == protocol.VoiceScopeRoom && callID != protocol.VoiceRoomCallID(communityID)) {
		return "", "", nil, fmt.Errorf("invalid voice routing metadata")
	}
	if encoded == "" || len(encoded) > base64.StdEncoding.EncodedLen(protocol.VoiceMaxMessageBytes) {
		return "", "", nil, fmt.Errorf("invalid voice ciphertext size")
	}
	ciphertext, err = base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(ciphertext) == 0 || len(ciphertext) > protocol.VoiceMaxMessageBytes {
		return "", "", nil, fmt.Errorf("invalid voice ciphertext")
	}
	return callID, scope, ciphertext, nil
}

// EncryptVoiceMessage validates, serializes, and encrypts one voice control
// message. The returned payload carries only public routing metadata and
// ciphertext; the community secret never leaves this client process.
func EncryptVoiceMessage(communityID, communitySecret string, id *protocol.PeerIdentity, message protocol.VoiceMessage) (string, error) {
	if !validVoiceIdentity(communityID, id) || communitySecret == "" ||
		message.CommunityID != communityID || message.From != id.ID {
		return "", fmt.Errorf("invalid voice message credentials")
	}
	if err := message.Validate(); err != nil {
		return "", err
	}
	if err := message.ValidateFresh(time.Now()); err != nil {
		return "", err
	}
	plaintext, err := protocol.MarshalVoiceMessage(message)
	if err != nil {
		return "", err
	}
	aad := protocol.VoiceSignalAAD(communityID, message.From, message.To, message.Scope, message.CallID)
	ciphertext, err := session.EncryptVoiceSignal(communitySecret, communityID, aad, plaintext)
	if err != nil {
		return "", err
	}
	if len(ciphertext) > protocol.VoiceMaxMessageBytes {
		return "", fmt.Errorf("encrypted voice message too large")
	}
	return message.CallID + "." + message.Scope + "." + base64.StdEncoding.EncodeToString(ciphertext), nil
}

// DecryptVoiceSignal authenticates the outer routing metadata, decrypts one
// message with the community key, and verifies that every inner routing field
// agrees with the envelope and the local identity.
func DecryptVoiceSignal(communityID, communitySecret string, id *protocol.PeerIdentity, signal VoiceSignal) (protocol.VoiceMessage, error) {
	if !validVoiceIdentity(communityID, id) || communitySecret == "" ||
		!protocol.ValidPeerIDHash(signal.From) || signal.From == id.ID || signal.TS <= 0 {
		return protocol.VoiceMessage{}, fmt.Errorf("invalid voice signal credentials")
	}
	callID, scope, ciphertext, err := parseVoicePayload(communityID, signal.Payload)
	if err != nil {
		return protocol.VoiceMessage{}, err
	}
	aad := protocol.VoiceSignalAAD(communityID, signal.From, id.ID, scope, callID)
	plaintext, err := session.DecryptVoiceSignal(communitySecret, communityID, aad, ciphertext)
	if err != nil {
		return protocol.VoiceMessage{}, err
	}
	message, err := protocol.ParseVoiceMessage(plaintext)
	if err != nil {
		return protocol.VoiceMessage{}, err
	}
	if message.CommunityID != communityID || message.From != signal.From || message.To != id.ID ||
		message.Scope != scope || message.CallID != callID {
		return protocol.VoiceMessage{}, fmt.Errorf("voice message routing mismatch")
	}
	if err := message.ValidateFresh(time.Now()); err != nil {
		return protocol.VoiceMessage{}, err
	}
	return message, nil
}

// SendVoiceSignal sends one encrypted signaling payload to a present peer.
// The call ID prefix is public routing metadata; the ciphertext remains opaque.
func SendVoiceSignal(serverURL, communityID, to, scope, callID string, ciphertext []byte, id *protocol.PeerIdentity) error {
	if len(ciphertext) == 0 || len(ciphertext) > protocol.VoiceMaxMessageBytes {
		return fmt.Errorf("invalid voice signal")
	}
	payload := callID + "." + scope + "." + base64.StdEncoding.EncodeToString(ciphertext)
	return SendVoicePayload(serverURL, communityID, to, payload, id)
}

// SendVoicePayload signs and sends an already encrypted payload. The parser
// verifies its public routing metadata before the signature covers the exact
// recipient and payload, preventing retargeting by a modified request.
func SendVoicePayload(serverURL, communityID, to, payload string, id *protocol.PeerIdentity) error {
	if !validVoiceIdentity(communityID, id) || !protocol.ValidPeerIDHash(to) || to == id.ID {
		return fmt.Errorf("invalid voice signal")
	}
	if _, _, _, err := parseVoicePayload(communityID, payload); err != nil {
		return err
	}
	endpoint, err := voiceEndpoint(serverURL, "/v1/voice/signal")
	if err != nil {
		return err
	}
	stamp := SignStamp(communityID, to+"|"+payload, id)
	body, _ := json.Marshal(map[string]any{
		"community_id": communityID,
		"from":         id.ID,
		"to":           to,
		"payload":      payload,
		"timestamp":    stamp.Timestamp,
		"signature":    stamp.Signature,
		"public_key":   stamp.PublicKey,
	})
	resp, err := PostJSON(endpoint.String(), body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return voiceHTTPError(resp, "voice signal")
	}
	return nil
}

// PollVoiceSignals retrieves and drains one peer's voice inbox. Both signatures
// cover the route payload and current community admission is required.
func PollVoiceSignals(serverURL, communityID string, id *protocol.PeerIdentity, communitySecret string) ([]VoiceSignal, error) {
	if !validVoiceIdentity(communityID, id) || communitySecret == "" {
		return nil, fmt.Errorf("invalid voice signal credentials")
	}
	u, err := voiceEndpoint(serverURL, "/v1/voice/signal")
	if err != nil {
		return nil, err
	}
	stamp, err := SignStampWithCommunity(communityID, "voice-signal-poll", id, communitySecret)
	if err != nil {
		return nil, err
	}
	query := u.Query()
	query.Set("community_id", communityID)
	query.Set("peer_id", id.ID)
	query.Set("timestamp", strconv.FormatInt(stamp.Timestamp, 10))
	query.Set("signature", stamp.Signature)
	query.Set("public_key", stamp.PublicKey)
	query.Set("community_signature", stamp.CommunitySignature)
	u.RawQuery = query.Encode()
	resp, err := GetURL(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, voiceHTTPError(resp, "voice signal poll")
	}
	raw, err := readVoiceResponse(resp, maxVoiceSignalResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("read voice signals: %w", err)
	}
	var messages []VoiceSignal
	if err := json.Unmarshal(raw, &messages); err != nil || messages == nil {
		return nil, fmt.Errorf("decode voice signals: invalid JSON array")
	}
	return messages, nil
}

// SetVoiceRoom joins or leaves the optional server-side room roster.
func SetVoiceRoom(serverURL, communityID, action string, id *protocol.PeerIdentity) (uint64, error) {
	if !validVoiceIdentity(communityID, id) || (action != "join" && action != "leave") {
		return 0, fmt.Errorf("invalid voice room action")
	}
	endpoint, err := voiceEndpoint(serverURL, "/v1/voice/room")
	if err != nil {
		return 0, err
	}
	stamp := SignStamp(communityID, action, id)
	body, _ := json.Marshal(map[string]any{
		"community_id": communityID,
		"peer_id":      id.ID,
		"action":       action,
		"timestamp":    stamp.Timestamp,
		"signature":    stamp.Signature,
		"public_key":   stamp.PublicKey,
	})
	resp, err := PostJSON(endpoint.String(), body)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, voiceHTTPError(resp, "voice room "+action)
	}
	raw, err := readVoiceResponse(resp, maxVoiceRoomResponseBytes)
	if err != nil {
		return 0, fmt.Errorf("read voice room response: %w", err)
	}
	var result *VoiceRoom
	if err := json.Unmarshal(raw, &result); err != nil || result == nil {
		return 0, fmt.Errorf("decode voice room response: invalid JSON object")
	}
	return result.Revision, nil
}

// GetVoiceRoom reads a revisioned roster snapshot with community proof.
func GetVoiceRoom(serverURL, communityID string, id *protocol.PeerIdentity, communitySecret string) (VoiceRoom, error) {
	if !validVoiceIdentity(communityID, id) || communitySecret == "" {
		return VoiceRoom{}, fmt.Errorf("invalid voice room credentials")
	}
	u, err := voiceEndpoint(serverURL, "/v1/voice/room")
	if err != nil {
		return VoiceRoom{}, err
	}
	stamp, err := SignStampWithCommunity(communityID, "voice-room-read", id, communitySecret)
	if err != nil {
		return VoiceRoom{}, err
	}
	query := u.Query()
	query.Set("community_id", communityID)
	query.Set("peer_id", id.ID)
	query.Set("timestamp", strconv.FormatInt(stamp.Timestamp, 10))
	query.Set("signature", stamp.Signature)
	query.Set("public_key", stamp.PublicKey)
	query.Set("community_signature", stamp.CommunitySignature)
	u.RawQuery = query.Encode()
	resp, err := GetURL(u.String())
	if err != nil {
		return VoiceRoom{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return VoiceRoom{}, voiceHTTPError(resp, "voice room read")
	}
	raw, err := readVoiceResponse(resp, maxVoiceRoomResponseBytes)
	if err != nil {
		return VoiceRoom{}, fmt.Errorf("read voice room: %w", err)
	}
	var room *VoiceRoom
	if err := json.Unmarshal(raw, &room); err != nil || room == nil {
		return VoiceRoom{}, fmt.Errorf("decode voice room: invalid JSON object")
	}
	return *room, nil
}

// LoadVoiceTranscribe asks the community server to load the speech model.
// The browser calls this when the participant checks the transcription box.
func LoadVoiceTranscribe(serverURL, communityID string, id *protocol.PeerIdentity) error {
	if !validVoiceIdentity(communityID, id) {
		return fmt.Errorf("invalid voice transcription request")
	}
	endpoint, err := voiceEndpoint(serverURL, "/v1/voice/transcribe/load")
	if err != nil {
		return err
	}
	stamp := SignStamp(communityID, "voice-transcribe-load", id)
	body, err := json.Marshal(map[string]any{
		"community_id": communityID,
		"from":         id.ID,
		"timestamp":    stamp.Timestamp,
		"signature":    stamp.Signature,
		"public_key":   stamp.PublicKey,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := voiceTranscribeClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return voiceHTTPError(resp, "voice transcription load")
	}
	_, err = readVoiceResponse(resp, maxVoiceErrorBodyBytes)
	return err
}

// ReleaseVoiceTranscribe tells the community server that this member's call has ended.
// The audio model stays loaded for a short delay so the transcript can still be requested.
func ReleaseVoiceTranscribe(serverURL, communityID string, id *protocol.PeerIdentity) error {
	if !validVoiceIdentity(communityID, id) {
		return fmt.Errorf("invalid voice transcription request")
	}
	endpoint, err := voiceEndpoint(serverURL, "/v1/voice/transcribe/release")
	if err != nil {
		return err
	}
	stamp := SignStamp(communityID, "voice-transcribe-release", id)
	body, err := json.Marshal(map[string]any{
		"community_id": communityID,
		"from":         id.ID,
		"timestamp":    stamp.Timestamp,
		"signature":    stamp.Signature,
		"public_key":   stamp.PublicKey,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := voiceTranscribeClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return voiceHTTPError(resp, "voice transcription release")
	}
	_, err = readVoiceResponse(resp, maxVoiceErrorBodyBytes)
	return err
}

// TranscribeVoice sends one WAV recording to the community server and returns
// the transcript. The signature covers the recording digest. The server address
// of the speech model is never part of this call.
func TranscribeVoice(serverURL, communityID, language string, wav []byte, id *protocol.PeerIdentity) (string, error) {
	if !validVoiceIdentity(communityID, id) || len(wav) == 0 {
		return "", fmt.Errorf("invalid voice transcription request")
	}
	if language != "" && language != "fr" && language != "en" {
		return "", fmt.Errorf("invalid transcription language")
	}
	endpoint, err := voiceEndpoint(serverURL, "/v1/voice/transcribe")
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(wav)
	payload := "voice-transcribe|" + hex.EncodeToString(sum[:]) + "|" + language
	stamp := SignStamp(communityID, payload, id)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fields := map[string]string{
		"community_id": communityID,
		"from":         id.ID,
		"language":     language,
		"timestamp":    strconv.FormatInt(stamp.Timestamp, 10),
		"signature":    stamp.Signature,
		"public_key":   stamp.PublicKey,
	}
	for _, name := range []string{"community_id", "from", "language", "timestamp", "signature", "public_key"} {
		if err := form.WriteField(name, fields[name]); err != nil {
			return "", err
		}
	}
	part, err := form.CreateFormFile("file", "session.wav")
	if err != nil {
		return "", err
	}
	if _, err := part.Write(wav); err != nil {
		return "", err
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, endpoint.String(), &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := voiceTranscribeClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", voiceHTTPError(resp, "voice transcription")
	}
	raw, err := readVoiceResponse(resp, maxVoiceTranscriptResponseBytes)
	if err != nil {
		return "", fmt.Errorf("read voice transcription: %w", err)
	}
	var result struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || strings.TrimSpace(result.Text) == "" {
		return "", fmt.Errorf("decode voice transcription: invalid JSON object")
	}
	return result.Text, nil
}

// voiceHTTPError preserves the HTTP status for caller retry policy and includes
// a small, bounded response excerpt for diagnostics.
func voiceHTTPError(resp *http.Response, action string) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxVoiceErrorBodyBytes))
	return newHTTPStatusErrorFromResponse(resp, fmt.Errorf("%s failed: %s: %s", action, resp.Status, body))
}
