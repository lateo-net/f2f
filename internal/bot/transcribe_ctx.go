package bot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// audioClipSeconds is the clip length Ollama uses for current speech models.
// A longer recording is cut into pieces before each native chat call.
const audioClipSeconds = 30

// audioTokenBase and audioTokensPerSecond bound one clip reply.
// They match the budget Ollama applies on its own transcription route.
const audioTokenBase = 64
const audioTokensPerSecond = 32

// transcribeWithContext transcribes through /api/chat so each call can repeat num_ctx.
// The OpenAI-compatible transcription route drops that option and reloads the model.
// The recording and the transcript are not logged.
func (c *Connector) transcribeWithContext(wav []byte, language string) (string, error) {
	if len(wav) == 0 {
		return "", fmt.Errorf("empty audio")
	}
	clips, err := splitPCMWav(wav, audioClipSeconds)
	if err != nil {
		c.NoteFailure("invalid audio")
		return "", err
	}
	deadline := time.Now().Add(transcriptionTimeout)
	var parts []string
	for _, clip := range clips {
		if clip.silent {
			continue
		}
		remain := deadline.Sub(time.Now())
		if remain <= 0 {
			c.NoteFailure("transcription timed out")
			return "", fmt.Errorf("transcription timed out")
		}
		text, err := c.transcribeClip(clip.wav, language, clip.seconds, remain)
		if err != nil {
			return "", err
		}
		if text != "" {
			parts = append(parts, text)
		}
	}
	text := strings.TrimSpace(strings.Join(parts, " "))
	if text == "" {
		c.NoteFailure("empty transcription")
		return "", fmt.Errorf("empty transcription")
	}
	c.noteOK()
	return text, nil
}

// transcribeClip sends one short WAV to /api/chat with the configured window.
func (c *Connector) transcribeClip(wav []byte, language string, seconds int, timeout time.Duration) (string, error) {
	predict := audioTokenBase + audioTokensPerSecond*seconds
	if predict < audioTokenBase {
		predict = audioTokenBase
	}
	payload := map[string]any{
		"model":  c.Model,
		"stream": false,
		"think":  false,
		"messages": []map[string]any{
			{"role": "system", "content": asrInstruction(language)},
			{"role": "user", "content": "", "images": []string{base64.StdEncoding.EncodeToString(wav)}},
		},
		"options": c.requestOptions(map[string]any{
			"temperature": 0,
			"num_predict": predict,
		}),
	}
	c.applyKeepAlive(payload)
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode transcription request: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/api/chat", bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("build transcription request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient(timeout).Do(req)
	if err != nil {
		c.NoteFailure("transcription request failed")
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTranscriptionResponse+1))
	if err != nil {
		c.NoteFailure("transcription response read failed")
		return "", fmt.Errorf("read transcription response: %w", err)
	}
	if len(body) > maxTranscriptionResponse {
		c.NoteFailure("transcription response too large")
		return "", fmt.Errorf("transcription response too large")
	}
	if resp.StatusCode != http.StatusOK {
		c.NoteFailure(fmt.Sprintf("transcription status %d", resp.StatusCode))
		return "", fmt.Errorf("transcription status %d", resp.StatusCode)
	}
	var parsed struct {
		Error   string `json:"error"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		c.NoteFailure("invalid transcription response")
		return "", fmt.Errorf("invalid transcription response")
	}
	if strings.TrimSpace(parsed.Error) != "" {
		c.NoteFailure("transcription failed")
		return "", fmt.Errorf("transcription failed")
	}
	return strings.TrimSpace(parsed.Message.Content), nil
}

// asrInstruction is the speech prompt used by the default audio model.
// User text stays out of the turn so the model transcribes instead of answering.
func asrInstruction(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "fr":
		return "Perform ASR in French."
	case "en":
		return "Perform ASR in English."
	default:
		return "Perform ASR."
	}
}

// audioClip is one PCM slice ready to send, or a silent slice that can be skipped.
type audioClip struct {
	wav     []byte
	seconds int
	silent  bool
}

// splitPCMWav cuts a PCM WAV into clips of at most clipSeconds.
// The server has already refused other containers; this parser still checks the header.
func splitPCMWav(wav []byte, clipSeconds int) ([]audioClip, error) {
	pcm, err := readPCMWav(wav)
	if err != nil {
		return nil, err
	}
	if clipSeconds <= 0 {
		return nil, fmt.Errorf("invalid wav recording")
	}
	frame := pcm.channels * pcm.bits / 8
	if frame <= 0 || pcm.sampleRate <= 0 {
		return nil, fmt.Errorf("invalid wav recording")
	}
	clipBytes := pcm.sampleRate * frame * clipSeconds
	if clipBytes <= 0 {
		return nil, fmt.Errorf("invalid wav recording")
	}
	var clips []audioClip
	for offset := 0; offset < len(pcm.data); offset += clipBytes {
		end := offset + clipBytes
		if end > len(pcm.data) {
			end = len(pcm.data)
		}
		piece := pcm.data[offset:end]
		seconds := (len(piece) + pcm.sampleRate*frame - 1) / (pcm.sampleRate * frame)
		if seconds < 1 {
			seconds = 1
		}
		clips = append(clips, audioClip{
			wav:     encodePCMWav(pcm, piece),
			seconds: seconds,
			silent:  pcmSilent(piece, pcm.bits),
		})
	}
	if len(clips) == 0 {
		return nil, fmt.Errorf("empty audio")
	}
	return clips, nil
}

// pcmWav is the format and sample bytes of one recording.
type pcmWav struct {
	channels   int
	sampleRate int
	bits       int
	data       []byte
}

// readPCMWav extracts PCM samples from a RIFF WAVE recording.
func readPCMWav(wav []byte) (pcmWav, error) {
	var out pcmWav
	if len(wav) < 44 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return out, fmt.Errorf("invalid wav recording")
	}
	offset := 12
	seenFmt, seenData := false, false
	for offset+8 <= len(wav) {
		chunk := string(wav[offset : offset+4])
		size := int(binary.LittleEndian.Uint32(wav[offset+4 : offset+8]))
		offset += 8
		if size < 0 || offset+size > len(wav) {
			return pcmWav{}, fmt.Errorf("invalid wav recording")
		}
		switch chunk {
		case "fmt ":
			if size < 16 {
				return pcmWav{}, fmt.Errorf("invalid wav recording")
			}
			format := int(binary.LittleEndian.Uint16(wav[offset : offset+2]))
			out.channels = int(binary.LittleEndian.Uint16(wav[offset+2 : offset+4]))
			out.sampleRate = int(binary.LittleEndian.Uint32(wav[offset+4 : offset+8]))
			out.bits = int(binary.LittleEndian.Uint16(wav[offset+14 : offset+16]))
			if format != 1 {
				return pcmWav{}, fmt.Errorf("invalid wav recording")
			}
			seenFmt = true
		case "data":
			out.data = wav[offset : offset+size]
			seenData = true
		}
		offset += size
		if size%2 == 1 {
			offset++
		}
	}
	if !seenFmt || !seenData || (out.channels != 1 && out.channels != 2) || (out.bits != 8 && out.bits != 16) {
		return pcmWav{}, fmt.Errorf("invalid wav recording")
	}
	if out.sampleRate < 8000 || out.sampleRate > 384000 || len(out.data) == 0 {
		return pcmWav{}, fmt.Errorf("invalid wav recording")
	}
	return out, nil
}

// encodePCMWav wraps one PCM slice in a WAV header the speech model can read.
func encodePCMWav(pcm pcmWav, data []byte) []byte {
	frame := pcm.channels * pcm.bits / 8
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+len(data)))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(pcm.channels))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(pcm.sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(pcm.sampleRate*frame))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(frame))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(pcm.bits))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))
	buf.Write(data)
	return buf.Bytes()
}

// pcmSilent reports a clip whose samples are all digital silence.
// 8-bit WAV silence is 128; 16-bit silence is 0.
func pcmSilent(data []byte, bits int) bool {
	if bits == 8 {
		for _, sample := range data {
			if sample != 128 {
				return false
			}
		}
		return len(data) > 0
	}
	for i := 0; i+1 < len(data); i += 2 {
		if data[i] != 0 || data[i+1] != 0 {
			return false
		}
	}
	return len(data) > 0
}
