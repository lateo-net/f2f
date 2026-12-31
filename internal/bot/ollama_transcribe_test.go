package bot

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestTranscribeSendsWAVAndLanguage checks the multipart call and the returned text.
func TestTranscribeSendsWAVAndLanguage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		if r.FormValue("model") != "lfm3-audio" || r.FormValue("language") != "fr" || r.FormValue("response_format") != "json" {
			t.Fatalf("fields model=%q language=%q format=%q", r.FormValue("model"), r.FormValue("language"), r.FormValue("response_format"))
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			t.Fatal(err)
		}
		file.Close()
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "  bonjour  "})
	}))
	defer srv.Close()
	got, err := New(srv.URL, "lfm3-audio").Transcribe([]byte("RIFF"), "fr")
	if err != nil || got != "bonjour" {
		t.Fatalf("transcript %q %v", got, err)
	}
}
