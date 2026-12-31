//go:build linux

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"f2f/internal/bot"
)

// TestBotInfoStaysWithTheModerator checks the refusal, the usage line, and a stubbed reading.
func TestBotInfoStaysWithTheModerator(t *testing.T) {
	s := &Server{
		communities: map[string]*Community{
			"cid": {creator: "alice"},
		},
	}
	if got := s.botInfo("cid", "bob", "/info mem"); got != "Cette information est réservée au modérateur de la communauté." {
		t.Fatalf("member: %q", got)
	}
	if got := s.botInfo("cid", "bob", "/info api"); !strings.Contains(got, "/v1/presence") {
		t.Fatalf("member api: %q", got)
	}
	if got := s.botInfo("cid", "alice", "/info"); !strings.Contains(got, "/info api") || !strings.Contains(got, "/info part") || !strings.Contains(got, "/info load") || !strings.Contains(got, "/info llm") {
		t.Fatalf("usage: %q", got)
	}
	if got := s.botInfo("cid", "alice", "/info part extra"); !strings.Contains(got, "/info mem") {
		t.Fatalf("extra words must not run a tool: %q", got)
	}

	prev := runInfoCommand
	prevKernel := kernelGPUStatusFunc
	kernelGPUStatusFunc = func() string { return "" }
	t.Cleanup(func() {
		runInfoCommand = prev
		kernelGPUStatusFunc = prevKernel
	})
	runInfoCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "free" && len(args) == 1 && args[0] == "-h" {
			return []byte("Mem: 1Gi 2Gi\n"), nil
		}
		return nil, exec.ErrNotFound
	}
	if got := s.botInfo("cid", "alice", "/info mem"); !strings.Contains(got, "| Indicateur | Valeur |") || !strings.Contains(got, "Mem: 1Gi 2Gi") {
		t.Fatalf("mem: %q", got)
	}
	if got := s.botInfo("cid", "alice", "/info mem"); got != "Réessaie dans un instant." {
		t.Fatalf("repeat: %q", got)
	}
	s.infoNext = nil
	if got := s.botInfo("cid", "alice", "/info gpu"); !strings.Contains(got, "Aucun GPU repéré ou information GPU système disponible") {
		t.Fatalf("gpu: %q", got)
	}
}

// TestBotInfoLoadTempAndOllama checks the three extra readings.
// The Ollama address and a failure reason stay out of the reply.
func TestBotInfoLoadTempAndOllama(t *testing.T) {
	prevL, prevU, prevT := readLoadDetail, readUptime, readCPUTemps
	t.Cleanup(func() {
		readLoadDetail, readUptime, readCPUTemps = prevL, prevU, prevT
	})
	readLoadDetail = func() (float64, float64, float64, int, bool) { return 0.4, 0.5, 0.6, 8, true }
	readUptime = func() (time.Duration, bool) { return 26*time.Hour + 5*time.Minute, true }
	readCPUTemps = func() []string { return []string{"Tctl : 49 °C", "nvidia — GPU : 61 °C"} }

	s := &Server{communities: map[string]*Community{"cid": {creator: "alice"}}}
	got := s.botInfo("cid", "alice", "/info load")
	if !strings.Contains(got, "| Indicateur | Valeur |") || !strings.Contains(got, "Charge (1, 5 et 15 min)") || !strings.Contains(got, "0.4, 0.5, 0.6") || !strings.Contains(got, "8 cœurs") || !strings.Contains(got, "En service depuis") || !strings.Contains(got, "1 j 2 h 5 min") {
		t.Fatalf("load: %q", got)
	}
	s.infoNext = nil
	if got = s.botInfo("cid", "alice", "/info temp"); !strings.Contains(got, "| Capteur | Température |") || !strings.Contains(got, "Tctl") || !strings.Contains(got, "49 °C") || !strings.Contains(got, "nvidia — GPU") || !strings.Contains(got, "61 °C") {
		t.Fatalf("temp: %q", got)
	}
	readCPUTemps = func() []string { return nil }
	s.infoNext = nil
	if got = s.botInfo("cid", "alice", "/info temp"); !strings.Contains(got, "n'est exposée") {
		t.Fatalf("no temp: %q", got)
	}

	s.infoNext = nil
	s.ollama = bot.New("", "hidden")
	if got = s.botInfo("cid", "alice", "/info llm"); !strings.Contains(got, "| Service LLM | désactivé |") || !strings.Contains(got, "| Modèle standard | hidden |") || !strings.Contains(got, "| Modèle audio | désactivé |") {
		t.Fatalf("off: %q", got)
	}
	s.infoNext = nil
	down := bot.New("http://secret-host.example:11434", "ministral")
	down.NoteFailure("dial secret-host.example")
	s.ollama = down
	got = s.botInfo("cid", "alice", "/info llm")
	if !strings.Contains(got, "| Service LLM | en échec |") || !strings.Contains(got, "| Modèle standard | ministral |") || !strings.Contains(got, "| Modèle audio | désactivé |") || strings.Contains(got, "secret-host") {
		t.Fatalf("down: %q", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "ministral"}}})
	}))
	defer srv.Close()
	up := bot.New(srv.URL, "ministral")
	if !up.Healthy() {
		t.Fatal("probe")
	}
	s.infoNext = nil
	s.ollama = up
	got = s.botInfo("cid", "alice", "/info llm")
	if !strings.Contains(got, "| Service LLM | opérationnel |") || !strings.Contains(got, "| Modèle standard | ministral |") || !strings.Contains(got, "| Modèle audio | désactivé |") || strings.Contains(got, srv.URL) {
		t.Fatalf("up: %q", got)
	}
}

// TestBotInfoLLMReportsAudioModel checks that the moderator reading names the
// speech model and still hides the endpoint address.
func TestBotInfoLLMReportsAudioModel(t *testing.T) {
	s := &Server{communities: map[string]*Community{"cid": {creator: "alice"}}}
	s.setTranscribeModel("", "lfm3-audio")
	got := s.botInfo("cid", "alice", "/info llm")
	if !strings.Contains(got, "| Modèle audio | lfm3-audio (endpoint LLM désactivé) |") {
		t.Fatalf("configured without endpoint: %q", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "lfm3-audio"}}})
	}))
	defer srv.Close()
	s.infoNext = nil
	s.setTranscribeModel(srv.URL, "lfm3-audio")
	got = s.botInfo("cid", "alice", "/info llm")
	if !strings.Contains(got, "| Modèle audio | lfm3-audio |") || strings.Contains(got, srv.URL) {
		t.Fatalf("enabled: %q", got)
	}
}

// TestFormatGPUSnapshotDropsCommandLines checks that a process argument never reaches the reply.
func TestFormatGPUSnapshotDropsCommandLines(t *testing.T) {
	raw := []byte(`[{
		"device_name": "AMD Radeon",
		"device_architecture": "RDNA 3",
		"temp": "49C",
		"fan_speed": "29%",
		"power_draw": "2W",
		"gpu_util": "0%",
		"mem_total": "1048576",
		"mem_used": "1024",
		"processes": [{
			"cmdline": "/usr/bin/firefox https://example.test/oauth?code=secret-token"
		}]
	}]`)
	got, ok := formatGPUSnapshot(raw)
	if !ok {
		t.Fatal("snapshot was not read")
	}
	if strings.Contains(got, "secret-token") || strings.Contains(got, "example.test") || !strings.Contains(got, "firefox") {
		t.Fatalf("summary: %q", got)
	}
	if !strings.Contains(got, "AMD Radeon (RDNA 3)") || !strings.Contains(got, "1.0 Kio / 1.0 Mio") {
		t.Fatalf("figures: %q", got)
	}
	if _, ok := formatGPUSnapshot([]byte("not json")); ok {
		t.Fatal("plain text was accepted")
	}
}
