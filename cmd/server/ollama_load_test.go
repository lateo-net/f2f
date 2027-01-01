//go:build linux

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"f2f/internal/bot"
)

// TestPreloadLoadsStandardModelWithoutChosenContext checks that startup loads
// the standard model even when its window is left to the endpoint, and that a
// configured expert model stays unloaded until a member asks for it.
func TestPreloadLoadsStandardModelWithoutChosenContext(t *testing.T) {
	var mu sync.Mutex
	var loaded []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/generate" {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read: %v", err)
			return
		}
		var req struct {
			Model   string         `json:"model"`
			Prompt  string         `json:"prompt"`
			Options map[string]any `json:"options"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("json: %v", err)
			return
		}
		if req.Prompt != "" {
			t.Errorf("load prompt %q", req.Prompt)
		}
		if len(req.Options) != 0 {
			t.Errorf("standard load sent options %+v", req.Options)
		}
		mu.Lock()
		loaded = append(loaded, req.Model)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":       req.Model,
			"response":    "",
			"done":        true,
			"done_reason": "load",
		})
	}))
	t.Cleanup(srv.Close)

	audio := bot.New(srv.URL, "lfm3-audio")
	audio.NumCtx = 8192
	expert := bot.New(srv.URL, "muse-glimmer:30b")
	expert.NumCtx = 32768
	s := &Server{
		ollama:           bot.New(srv.URL, "ministral-3:3b"),
		ollamaExpert:     expert,
		ollamaTranscribe: audio,
	}
	s.preloadOllamaModels()

	mu.Lock()
	defer mu.Unlock()
	if len(loaded) != 1 || loaded[0] != "ministral-3:3b" {
		t.Fatalf("loaded %v", loaded)
	}
}
