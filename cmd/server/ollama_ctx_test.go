//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadConfigKeepsChosenContext checks that an administrator window, including
// 1024000, is kept, and that an unusable value falls back to the endpoint.
func TestLoadConfigKeepsChosenContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	body := []byte(`{"ollama_num_ctx":32768,"ollama_expert_num_ctx":1024000,"ollama_transcribe_num_ctx":64}`)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(path)
	if cfg.OllamaNumCtx != 32768 || cfg.OllamaExpertNumCtx != 1024000 {
		t.Fatalf("windows %+v", cfg)
	}
	if cfg.OllamaTranscribeNumCtx != 0 {
		t.Fatalf("short window kept: %d", cfg.OllamaTranscribeNumCtx)
	}
	if loadConfig("").OllamaNumCtx != 0 {
		t.Fatal("omitted window must stay with the endpoint")
	}
}
