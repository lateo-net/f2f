package bot

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestTranscribeWithContextUsesChat checks that a configured window is sent on
// the native chat route, which can keep that window. The compatibility route cannot.
func TestTranscribeWithContextUsesChat(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("json: %v", err)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]string{"content": " bonjour "},
		})
	}))
	t.Cleanup(srv.Close)

	model := New(srv.URL, "lfm3-audio")
	model.NumCtx = 4096
	text, err := model.Transcribe(testBotWav(16000, 1600), "fr")
	if err != nil || text != "bonjour" {
		t.Fatalf("transcript %q %v", text, err)
	}
	options, _ := got["options"].(map[string]any)
	if options["num_ctx"] != float64(4096) {
		t.Fatalf("options %+v", got["options"])
	}
	if got["think"] != false {
		t.Fatalf("think %+v", got["think"])
	}
}

// TestSplitPCMWavCutsLongAudio checks the 30-second clip used by the speech models.
func TestSplitPCMWavCutsLongAudio(t *testing.T) {
	clips, err := splitPCMWav(testBotWav(8000, 8000*31), audioClipSeconds)
	if err != nil {
		t.Fatal(err)
	}
	if len(clips) != 2 || clips[0].seconds != 30 || clips[1].seconds != 1 {
		t.Fatalf("clips %+v", clips)
	}
}

// testBotWav builds a mono 16-bit WAV. A non-zero first sample keeps the clip audible.
func testBotWav(rate, samples int) []byte {
	data := make([]byte, samples*2)
	if len(data) >= 2 {
		data[0] = 1
	}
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
