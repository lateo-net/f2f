//go:build linux

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"f2f/internal/bot"
	"f2f/internal/protocol"
)

const (
	// maxVoiceTranscribeWAV is the largest PCM recording accepted for one session.
	// 256 MiB holds the client's 16 kHz mono 16-bit WAV for Ollama's two-hour
	// limit, and stays under the 512 MiB multipart cap of the speech endpoint.
	maxVoiceTranscribeWAV int64 = 256 << 20
	// maxVoiceTranscribeBody leaves room for the multipart fields around that recording.
	maxVoiceTranscribeBody int64 = maxVoiceTranscribeWAV + (64 << 10)
	// maxVoiceTranscribeSeconds matches the two hours accepted by the speech endpoint.
	maxVoiceTranscribeSeconds = 7200
	// voiceTranscribeReadTimeout lets a large recording finish uploading. The
	// server-wide read timeout stays shorter for the other routes.
	voiceTranscribeReadTimeout = 512 * time.Second
	// voiceTranscribeWriteTimeout covers that upload and the speech-model wait.
	voiceTranscribeWriteTimeout = 64 * time.Minute
	// voiceTranscribeConcurrency is how many recordings the server sends to the
	// speech model at once.
	voiceTranscribeConcurrency = 2
	// voiceTranscribeGapSeconds is the minimum delay between two requests from one member.
	voiceTranscribeGapSeconds = 64
	// voiceTranscribeLoadGapSeconds limits how often one member may ask to load the audio model.
	voiceTranscribeLoadGapSeconds = 8
	// maxVoiceTranscribeLoadBody bounds the signed load request.
	maxVoiceTranscribeLoadBody int64 = 2048
	// voiceTranscribeLoadWriteTimeout covers one audio-model load. The ordinary
	// server write timeout is shorter than that load.
	voiceTranscribeLoadWriteTimeout = 512 * time.Second
	// voiceTranscribeKeepAlive keeps the audio model resident for the longest
	// planned call. Ollama would otherwise unload an idle model after a few minutes.
	voiceTranscribeKeepAlive = "2h"
	// voiceTranscribeHoldMax drops a hold whose client never reported the end of the call.
	voiceTranscribeHoldMax = 2 * time.Hour
	// maxVoiceTranscriptBytes bounds the text returned to the participant.
	maxVoiceTranscriptBytes = 1 << 20
)

// setTranscribeModel enables session transcription when both the endpoint and
// the model tag are set. An empty tag leaves the route disabled. The tag is
// kept so /info llm can still name the configured audio model.
func (s *Server) setTranscribeModel(url, model string) {
	model = strings.TrimSpace(model)
	url = strings.TrimSpace(url)
	s.ollamaTranscribeModel = model
	if url == "" || model == "" {
		s.ollamaTranscribe = nil
		return
	}
	s.ollamaTranscribe = bot.New(url, model)
	s.ollamaTranscribe.KeepAlive = voiceTranscribeKeepAlive
}

// setDecisionModel prepares the decision connector when both the endpoint and
// the tag are set. The model can be loaded, but moderation still asks the standard model.
func (s *Server) setDecisionModel(url, model string) {
	model = strings.TrimSpace(model)
	url = strings.TrimSpace(url)
	s.ollamaDecisionModel = model
	if url == "" || model == "" {
		s.ollamaDecision = nil
		return
	}
	s.ollamaDecision = bot.New(url, model)
}

// voiceTranscribeEnabled reports whether participants may send a recording.
// The model name and the Ollama address stay off the public info response.
func (s *Server) voiceTranscribeEnabled() bool {
	return !s.transcribeDisabled && s.ollamaTranscribe != nil && s.ollamaTranscribe.Enabled()
}

// voiceTranscribePayload is the signed text for one recording.
// The digest covers the WAV bytes, so a changed file fails the signature.
func voiceTranscribePayload(sum, language string) string {
	return "voice-transcribe|" + sum + "|" + language
}

// voiceTranscribeLoadPayload is the signed text for one audio-model load.
func voiceTranscribeLoadPayload() string {
	return "voice-transcribe-load"
}

// voiceTranscribeReleasePayload is the signed text for the end of one call.
func voiceTranscribeReleasePayload() string {
	return "voice-transcribe-release"
}

// voiceTranscribeUnloadDelay is how long the audio model stays loaded after
// the last participant reports that the call has ended.
var voiceTranscribeUnloadDelay = 8 * time.Minute

// voiceTranscribeWatchInterval is how often a hold older than the call cap is dropped.
var voiceTranscribeWatchInterval = time.Minute

// voiceTranscribeLoadRequest asks the server to load the speech model.
type voiceTranscribeLoadRequest struct {
	CommunityID string `json:"community_id"`
	From        string `json:"from"`
	Timestamp   int64  `json:"timestamp"`
	Signature   string `json:"signature"`
	PublicKey   string `json:"public_key"`
}

// handleVoiceTranscribeLoad loads the speech model after a present member
// checks the transcription box. The recording itself is not part of this call.
func (s *Server) handleVoiceTranscribeLoad(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(voiceTranscribeLoadWriteTimeout))
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.voiceTranscribeEnabled() {
		http.Error(w, "voice transcription unavailable", http.StatusServiceUnavailable)
		return
	}
	if !s.allowNamed(&s.transcribeLimit, "load-ip|"+clientIP(r), 1.0/8.0, 2) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	var req voiceTranscribeLoadRequest
	if err := decodeCappedJSON(r, maxVoiceTranscribeLoadBody, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.From) {
		http.Error(w, "invalid transcription request", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok || !signedPeer(pub, req.CommunityID, req.From, req.Timestamp, []byte(voiceTranscribeLoadPayload()), sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	c := s.existingCommunity(req.CommunityID)
	if !s.admit(w, c, req.From) {
		return
	}
	if !s.allowNamed(&s.transcribeLimit, "load|"+req.From+"|"+req.CommunityID, 1.0/float64(voiceTranscribeLoadGapSeconds), 2) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	if err := s.loadTranscribeModel(); err != nil {
		http.Error(w, "transcription model unavailable", http.StatusBadGateway)
		return
	}
	s.holdTranscribeModel(req.From, req.CommunityID)
	log.Printf("voice transcription model loaded for %s in %s", req.From, req.CommunityID)
	s.clearFailures(clientIP(r), req.CommunityID)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]bool{"loaded": true})
}

// handleVoiceTranscribeRelease records that this member's call has ended.
// The audio model stays loaded for eight minutes so the transcript can still be requested.
func (s *Server) handleVoiceTranscribeRelease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.voiceTranscribeEnabled() {
		http.Error(w, "voice transcription unavailable", http.StatusServiceUnavailable)
		return
	}
	if !s.allowNamed(&s.transcribeLimit, "release-ip|"+clientIP(r), 1.0/8.0, 2) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	var req voiceTranscribeLoadRequest
	if err := decodeCappedJSON(r, maxVoiceTranscribeLoadBody, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !protocol.ValidCommunityID(req.CommunityID) || !protocol.ValidPeerIDHash(req.From) {
		http.Error(w, "invalid transcription request", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, req.CommunityID) {
		return
	}
	pub, sig, ok := parsePeerKey(req.PublicKey, req.Signature)
	if !ok || !signedPeer(pub, req.CommunityID, req.From, req.Timestamp, []byte(voiceTranscribeReleasePayload()), sig) {
		s.rejectSig(w, r, req.CommunityID)
		return
	}
	c := s.existingCommunity(req.CommunityID)
	if !s.admit(w, c, req.From) {
		return
	}
	if !s.allowNamed(&s.transcribeLimit, "release|"+req.From+"|"+req.CommunityID, 1.0/float64(voiceTranscribeLoadGapSeconds), 2) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	s.releaseTranscribeHold(req.From, req.CommunityID)
	s.clearFailures(clientIP(r), req.CommunityID)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]bool{"released": true})
}

// loadTranscribeModel loads the speech model and refreshes its keep-alive.
// The configured window is sent with the load when the administrator set one.
func (s *Server) loadTranscribeModel() error {
	s.transcribeLoadMu.Lock()
	defer s.transcribeLoadMu.Unlock()
	if s.ollamaTranscribe == nil || !s.ollamaTranscribe.Enabled() {
		return errString("voice transcription unavailable")
	}
	s.cancelTranscribeUnloadLocked()
	err := s.ollamaTranscribe.Load()
	if errors.Is(err, bot.ErrGenerateUnsupported) {
		err = s.ollamaTranscribe.LoadDecision()
	}
	if err == nil {
		s.transcribeResident = true
	}
	return err
}

// holdTranscribeModel remembers that this member still needs the audio model.
func (s *Server) holdTranscribeModel(peerID, communityID string) {
	s.transcribeLoadMu.Lock()
	defer s.transcribeLoadMu.Unlock()
	if s.transcribeHolds == nil {
		s.transcribeHolds = make(map[string]time.Time)
	}
	s.transcribeHolds[peerID+"|"+communityID] = time.Now()
	s.cancelTranscribeUnloadLocked()
}

// releaseTranscribeHold drops one member. The last release starts the unload delay.
func (s *Server) releaseTranscribeHold(peerID, communityID string) {
	s.transcribeLoadMu.Lock()
	defer s.transcribeLoadMu.Unlock()
	delete(s.transcribeHolds, peerID+"|"+communityID)
	if len(s.transcribeHolds) == 0 {
		s.scheduleTranscribeUnloadLocked()
	}
}

// cancelTranscribeUnloadLocked stops a pending unload. The caller holds transcribeLoadMu.
func (s *Server) cancelTranscribeUnloadLocked() {
	s.transcribeUnloadGen++
	if s.transcribeUnloadTimer != nil {
		s.transcribeUnloadTimer.Stop()
		s.transcribeUnloadTimer = nil
	}
}

// scheduleTranscribeUnloadLocked unloads the audio model after the post-call delay.
// The caller holds transcribeLoadMu.
func (s *Server) scheduleTranscribeUnloadLocked() {
	if !s.transcribeResident {
		return
	}
	s.cancelTranscribeUnloadLocked()
	gen := s.transcribeUnloadGen
	s.transcribeUnloadTimer = time.AfterFunc(voiceTranscribeUnloadDelay, func() {
		s.unloadTranscribeIfIdle(gen)
	})
}

// unloadTranscribeIfIdle drops the audio model when no call still holds it
// and no transcription is running.
func (s *Server) unloadTranscribeIfIdle(gen uint64) {
	s.transcribeLoadMu.Lock()
	defer s.transcribeLoadMu.Unlock()
	if gen != s.transcribeUnloadGen || len(s.transcribeHolds) > 0 || !s.transcribeResident {
		return
	}
	if s.transcribeRunning() {
		s.scheduleTranscribeUnloadLocked()
		return
	}
	if s.ollamaTranscribe == nil || !s.ollamaTranscribe.Enabled() {
		s.transcribeResident = false
		return
	}
	if err := s.ollamaTranscribe.Unload(); err != nil {
		log.Printf("voice transcription model: unload failed")
		s.scheduleTranscribeUnloadLocked()
		return
	}
	s.transcribeResident = false
	log.Printf("voice transcription model unloaded")
}

// transcribeRunning reports whether a recording is being transcribed.
func (s *Server) transcribeRunning() bool {
	s.transcribeMu.Lock()
	defer s.transcribeMu.Unlock()
	return len(s.transcribeBusy) > 0
}

// watchTranscribeUnload drops holds whose client never reported the end of the call.
// The two-hour cap matches the longest recording the server accepts.
func (s *Server) watchTranscribeUnload(stop <-chan struct{}) {
	ticker := time.NewTicker(voiceTranscribeWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			s.expireTranscribeHolds(time.Now())
		}
	}
}

// expireTranscribeHolds removes holds older than the longest planned call
// and unloads the audio model when none remain.
func (s *Server) expireTranscribeHolds(now time.Time) {
	s.transcribeLoadMu.Lock()
	defer s.transcribeLoadMu.Unlock()
	for key, held := range s.transcribeHolds {
		if now.Sub(held) > voiceTranscribeHoldMax {
			delete(s.transcribeHolds, key)
		}
	}
	if len(s.transcribeHolds) == 0 && s.transcribeResident && !s.transcribeRunning() {
		s.scheduleTranscribeUnloadLocked()
	}
}

// finishTranscribeUse refreshes the audio-model keep-alive after one transcription
// and starts the unload delay when no call still holds the model.
func (s *Server) finishTranscribeUse() {
	_ = s.loadTranscribeModel()
	s.transcribeLoadMu.Lock()
	defer s.transcribeLoadMu.Unlock()
	if len(s.transcribeHolds) == 0 {
		s.scheduleTranscribeUnloadLocked()
	}
}

// handleVoiceTranscribe accepts one signed WAV from a present member, asks the
// configured speech model for a transcript, and returns the text. The recording
// and the transcript are not stored and are not written to the log.
func (s *Server) handleVoiceTranscribe(w http.ResponseWriter, r *http.Request) {
	receivedAt := time.Now()
	extendVoiceTranscribeDeadlines(w)
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.voiceTranscribeEnabled() {
		http.Error(w, "voice transcription unavailable", http.StatusServiceUnavailable)
		return
	}
	if !s.allowNamed(&s.transcribeLimit, "ip|"+clientIP(r), 1.0/8.0, 2) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxVoiceTranscribeBody)
	fields, wav, err := readVoiceTranscribeForm(r)
	if err != nil {
		http.Error(w, "invalid transcription upload", http.StatusBadRequest)
		return
	}
	if int64(len(wav)) > maxVoiceTranscribeWAV {
		http.Error(w, "recording too large", http.StatusRequestEntityTooLarge)
		return
	}
	cid := fields["community_id"]
	peerID := fields["from"]
	language := fields["language"]
	if !protocol.ValidCommunityID(cid) || !protocol.ValidPeerIDHash(peerID) || !validTranscribeLanguage(language) {
		http.Error(w, "invalid transcription request", http.StatusBadRequest)
		return
	}
	if err := validateTranscribeWAV(wav); err != nil {
		http.Error(w, "invalid wav recording", http.StatusBadRequest)
		return
	}
	if !s.checkAuthAllowed(w, r, cid) {
		return
	}
	ts, err := strconv.ParseInt(fields["timestamp"], 10, 64)
	if err != nil {
		http.Error(w, "bad timestamp", http.StatusBadRequest)
		return
	}
	pub, sig, ok := parsePeerKey(fields["public_key"], fields["signature"])
	sum := sha256.Sum256(wav)
	payload := voiceTranscribePayload(hex.EncodeToString(sum[:]), language)
	// Freshness is judged when the request arrived. Reading a large WAV can
	// take longer than the usual signature window.
	if !ok || !signedPeerAt(pub, cid, peerID, ts, []byte(payload), sig, receivedAt) {
		s.rejectSig(w, r, cid)
		return
	}
	c := s.existingCommunity(cid)
	if !s.admit(w, c, peerID) {
		return
	}
	if !s.allowNamed(&s.transcribeLimit, peerID+"|"+cid, 1.0/float64(voiceTranscribeGapSeconds), 1) {
		http.Error(w, "rate limit", http.StatusTooManyRequests)
		return
	}
	if !s.beginTranscribe(peerID) {
		http.Error(w, "transcription already running", http.StatusTooManyRequests)
		return
	}
	defer s.endTranscribe(peerID)
	select {
	case s.transcribeSlots <- struct{}{}:
		defer func() { <-s.transcribeSlots }()
	case <-time.After(32 * time.Second):
		http.Error(w, "transcription busy", http.StatusTooManyRequests)
		return
	case <-r.Context().Done():
		return
	}
	s.transcribeLoadMu.Lock()
	s.cancelTranscribeUnloadLocked()
	s.transcribeLoadMu.Unlock()
	text, err := s.ollamaTranscribe.Transcribe(wav, language)
	s.finishTranscribeUse()
	if err != nil {
		http.Error(w, "transcription failed", http.StatusBadGateway)
		return
	}
	if len(text) > maxVoiceTranscriptBytes {
		http.Error(w, "transcription too large", http.StatusBadGateway)
		return
	}
	log.Printf("voice transcription from %s in %s (%d bytes)", peerID, cid, len(wav))
	s.clearFailures(clientIP(r), cid)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": text})
}

// extendVoiceTranscribeDeadlines lengthens the read and write deadlines of this
// request only. A recorder that cannot set deadlines, such as a test writer,
// keeps the server defaults.
func extendVoiceTranscribeDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(voiceTranscribeReadTimeout))
	_ = rc.SetWriteDeadline(time.Now().Add(voiceTranscribeWriteTimeout))
}

// beginTranscribe marks one member as busy. A second upload from the same
// member is refused until the first call finishes.
func (s *Server) beginTranscribe(peerID string) bool {
	s.transcribeMu.Lock()
	defer s.transcribeMu.Unlock()
	if s.transcribeBusy == nil {
		s.transcribeBusy = make(map[string]bool)
	}
	if s.transcribeBusy[peerID] {
		return false
	}
	s.transcribeBusy[peerID] = true
	return true
}

// endTranscribe releases the member slot taken by beginTranscribe.
func (s *Server) endTranscribe(peerID string) {
	s.transcribeMu.Lock()
	delete(s.transcribeBusy, peerID)
	s.transcribeMu.Unlock()
}

// validTranscribeLanguage accepts an empty tag, which lets the model detect the
// language, or fr and en from the client interface.
func validTranscribeLanguage(language string) bool {
	return language == "" || language == "fr" || language == "en"
}

// readVoiceTranscribeForm reads the signed fields and one WAV part.
// Unknown parts are ignored. A second file part is refused.
func readVoiceTranscribeForm(r *http.Request) (map[string]string, []byte, error) {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "multipart/form-data" || params["boundary"] == "" {
		return nil, nil, io.ErrUnexpectedEOF
	}
	reader := multipart.NewReader(r.Body, params["boundary"])
	fields := make(map[string]string)
	var wav []byte
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		name := part.FormName()
		if name == "file" {
			if wav != nil {
				part.Close()
				return nil, nil, io.ErrUnexpectedEOF
			}
			wav, err = io.ReadAll(io.LimitReader(part, maxVoiceTranscribeWAV+1))
			part.Close()
			if err != nil {
				return nil, nil, err
			}
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(part, 512))
		part.Close()
		if err != nil || len(raw) > 256 {
			return nil, nil, io.ErrUnexpectedEOF
		}
		fields[name] = string(raw)
	}
	if len(wav) == 0 {
		return nil, nil, io.ErrUnexpectedEOF
	}
	return fields, wav, nil
}

// validateTranscribeWAV accepts a PCM WAV whose duration stays within the
// session cap. Other containers are refused before the recording is sent on.
func validateTranscribeWAV(wav []byte) error {
	if len(wav) < 44 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return errInvalidWAV
	}
	offset := 12
	var (
		format, channels, bits int
		sampleRate, dataBytes  int
		seenFmt, seenData      bool
	)
	for offset+8 <= len(wav) {
		chunk := string(wav[offset : offset+4])
		size := int(uint32(wav[offset+4]) | uint32(wav[offset+5])<<8 | uint32(wav[offset+6])<<16 | uint32(wav[offset+7])<<24)
		offset += 8
		if size < 0 || offset+size > len(wav) {
			return errInvalidWAV
		}
		switch chunk {
		case "fmt ":
			if size < 16 {
				return errInvalidWAV
			}
			format = int(wav[offset]) | int(wav[offset+1])<<8
			channels = int(wav[offset+2]) | int(wav[offset+3])<<8
			sampleRate = int(wav[offset+4]) | int(wav[offset+5])<<8 | int(wav[offset+6])<<16 | int(wav[offset+7])<<24
			bits = int(wav[offset+14]) | int(wav[offset+15])<<8
			seenFmt = true
		case "data":
			dataBytes = size
			seenData = true
		}
		offset += size
		if size%2 == 1 {
			offset++
		}
	}
	if !seenFmt || !seenData || format != 1 || (channels != 1 && channels != 2) || (bits != 8 && bits != 16) {
		return errInvalidWAV
	}
	if sampleRate < 8000 || sampleRate > 384000 || dataBytes <= 0 {
		return errInvalidWAV
	}
	bytesPerSecond := channels * sampleRate * (bits / 8)
	if bytesPerSecond <= 0 || dataBytes/bytesPerSecond > maxVoiceTranscribeSeconds {
		return errInvalidWAV
	}
	return nil
}

// errInvalidWAV is returned when a recording is not a usable PCM WAV.
var errInvalidWAV = errString("invalid wav recording")

// errString is a small error value for WAV checks.
type errString string

// Error returns the refusal text.
func (e errString) Error() string { return string(e) }
