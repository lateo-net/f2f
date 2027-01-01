//go:build linux

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"f2f/internal/protocol"
)

// TestLoadConfigTranscribeDefault checks that transcription stays off unless a
// model is named, even when the speech endpoint itself is configured.
func TestLoadConfigTranscribeDefault(t *testing.T) {
	if got := loadConfig("").OllamaTranscribeModel; got != "" {
		t.Fatalf("default = %q", got)
	}
	path := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(path, []byte(`{"listen":":8080","ollama_url":"http://127.0.0.1:11434"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := loadConfig(path).OllamaTranscribeModel; got != "" {
		t.Fatalf("omitted key = %q", got)
	}
	if err := os.WriteFile(path, []byte(`{"ollama_transcribe_model":""}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := loadConfig(path).OllamaTranscribeModel; got != "" {
		t.Fatalf("disabled = %q", got)
	}
	if err := os.WriteFile(path, []byte(`{"ollama_transcribe_model":"lfm3-audio"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := loadConfig(path).OllamaTranscribeModel; got != "lfm3-audio" {
		t.Fatalf("configured = %q", got)
	}
	if !loadConfig("").AllowTranscribe || !loadConfig("").AllowHooks || !loadConfig("").AllowFiles {
		t.Fatal("omitted admin switches should stay on")
	}
	if err := os.WriteFile(path, []byte(`{"allow_transcribe":false,"allow_hooks":false,"allow_files":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(path)
	if cfg.AllowTranscribe || cfg.AllowHooks || cfg.AllowFiles {
		t.Fatalf("explicit off: transcribe=%v hooks=%v files=%v", cfg.AllowTranscribe, cfg.AllowHooks, cfg.AllowFiles)
	}
}

// TestTranscribeSwitchOverridesTheModel checks that allow_transcribe false
// keeps the route closed even when a speech model is configured.
func TestTranscribeSwitchOverridesTheModel(t *testing.T) {
	s := &Server{transcribeDisabled: true}
	s.setTranscribeModel("http://127.0.0.1:9", "lfm3-audio")
	if s.voiceTranscribeEnabled() {
		t.Fatal("transcription stayed open after the administrator switch")
	}
}

// TestTranscribeStaysOffWithoutModel checks that an endpoint alone does not
// open the transcription route.
func TestTranscribeStaysOffWithoutModel(t *testing.T) {
	s := &Server{}
	s.setTranscribeModel("http://127.0.0.1:9", "")
	if s.voiceTranscribeEnabled() {
		t.Fatal("transcription enabled without a model")
	}
}

// TestValidateTranscribeWAV checks a short PCM recording and rejects other bytes.
func TestValidateTranscribeWAV(t *testing.T) {
	if err := validateTranscribeWAV(testPCMWav(16000, 1600)); err != nil {
		t.Fatal(err)
	}
	if err := validateTranscribeWAV([]byte("not a wav")); err == nil {
		t.Fatal("accepted a non-wav recording")
	}
}

// TestVoiceTranscribeReturnsModelText checks admission, the signature, and the
// transcript returned by a compatible endpoint.
func TestVoiceTranscribeReturnsModelText(t *testing.T) {
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("multipart: %v", err)
		}
		if r.FormValue("model") != "lfm3-audio" || r.FormValue("language") != "fr" {
			t.Errorf("model %q language %q", r.FormValue("model"), r.FormValue("language"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"bonjour la session"}`))
	}))
	defer ollama.Close()

	s, cid := wallChainFixture(t)
	s.transcribeSlots = make(chan struct{}, voiceTranscribeConcurrency)
	s.setTranscribeModel(ollama.URL, "lfm3-audio")
	id, err := protocol.NewPeerIdentity()
	if err != nil {
		t.Fatal(err)
	}
	announcePresence(t, s, cid, id)
	wav := testPCMWav(16000, 1600)
	rec := postVoiceTranscribe(t, s, cid, id, "fr", wav, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("transcribe: %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Text != "bonjour la session" {
		t.Fatalf("body %s", rec.Body.String())
	}

	unsigned := postVoiceTranscribe(t, s, cid, id, "fr", wav, false)
	if unsigned.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned: %d %s", unsigned.Code, unsigned.Body.String())
	}
}

// TestServerInfoHidesTranscribeModel checks that /v1/info only says whether
// transcription is available.
func TestServerInfoHidesTranscribeModel(t *testing.T) {
	s := &Server{}
	s.setTranscribeModel("http://127.0.0.1:9", "lfm3-audio")
	rec := httptest.NewRecorder()
	s.handleServerInfo(rec, httptest.NewRequest(http.MethodGet, "/v1/info", nil))
	body := rec.Body.String()
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"voice_transcribe":true`)) || bytes.Contains(rec.Body.Bytes(), []byte("lfm3-audio")) || bytes.Contains(rec.Body.Bytes(), []byte("127.0.0.1")) {
		t.Fatalf("info: %s", body)
	}
}

// postVoiceTranscribe sends one recording. signed controls whether the digest
// is covered by the peer signature.
func postVoiceTranscribe(t *testing.T, s *Server, cid string, id *protocol.PeerIdentity, language string, wav []byte, signed bool) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	sum := sha256.Sum256(wav)
	ts := time.Now().Unix()
	payload := voiceTranscribePayload(hex.EncodeToString(sum[:]), language)
	sig := id.Sign(cid, id.ID, ts, []byte(payload))
	if !signed {
		sig = id.Sign(cid, id.ID, ts, []byte("voice-transcribe|00|"+language))
	}
	fields := map[string]string{
		"community_id": cid,
		"from":         id.ID,
		"language":     language,
		"timestamp":    strconv.FormatInt(ts, 10),
		"public_key":   base64.StdEncoding.EncodeToString(id.PublicKey),
		"signature":    base64.StdEncoding.EncodeToString(sig),
	}
	for name, value := range fields {
		if err := form.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	part, err := form.CreateFormFile("file", "session.wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(wav); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/voice/transcribe", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	rec := httptest.NewRecorder()
	s.handleVoiceTranscribe(rec, req)
	return rec
}

// testPCMWav builds a mono 16-bit WAV of the requested sample count.
func testPCMWav(rate, samples int) []byte {
	data := make([]byte, samples*2)
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+len(data)))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(rate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(rate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))
	buf.Write(data)
	return buf.Bytes()
}
