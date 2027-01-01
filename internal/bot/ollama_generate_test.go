package bot

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// assistantOllama serves a loaded window and records the generate request.
func assistantOllama(t *testing.T, got *map[string]any, window int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ps":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{{
					"name":           "expert",
					"model":          "expert",
					"context_length": window,
				}},
			})
		case "/api/generate":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read: %v", err)
				return
			}
			if err := json.Unmarshal(body, got); err != nil {
				t.Errorf("json: %v", err)
				return
			}
			if (*got)["stream"] == true {
				_, _ = w.Write([]byte(`{"response":"ok","done":true,"done_reason":"stop","prompt_eval_count":12,"eval_count":2}` + "\n"))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response":          "ok",
				"done_reason":       "stop",
				"prompt_eval_count": 12,
				"eval_count":        2,
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

// TestAssistantGenerateLeavesContextToOllama checks that an unset window sends
// no num_ctx, and that both profiles refuse a silent truncation.
func TestAssistantGenerateLeavesContextToOllama(t *testing.T) {
	var got map[string]any
	srv := assistantOllama(t, &got, 4096)
	t.Cleanup(srv.Close)

	std := New(srv.URL, "standard")
	if _, err := std.Generate("hello"); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["options"]; ok {
		t.Fatalf("standard options %+v", got["options"])
	}
	if got["truncate"] != false || got["shift"] != false {
		t.Fatalf("standard truncate %+v", got)
	}

	expert := New(srv.URL, "expert")
	gen, err := expert.GenerateLongReply("hello")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["options"]; ok {
		t.Fatalf("expert options %+v", got["options"])
	}
	if got["truncate"] != false || got["shift"] != false {
		t.Fatalf("expert truncate %+v", got)
	}
	if gen.PromptTokens != 12 || gen.ReplyTokens != 2 || gen.DoneReason != "stop" {
		t.Fatalf("counts %+v", gen)
	}
	if expert.LoadedContext() != 4096 {
		t.Fatalf("loaded context %d", expert.LoadedContext())
	}
}

// TestExpertStreamLeavesContextToOllama checks the streamed expert call
// uses the same refusal of silent truncation.
func TestExpertStreamLeavesContextToOllama(t *testing.T) {
	var got map[string]any
	srv := assistantOllama(t, &got, 8192)
	t.Cleanup(srv.Close)

	expert := New(srv.URL, "expert")
	gen, err := expert.GenerateLongStreamReply(nil, "hello", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["options"]; ok {
		t.Fatalf("expert stream options %+v", got["options"])
	}
	if got["truncate"] != false {
		t.Fatalf("stream truncate %+v", got)
	}
	if gen.Text != "ok" || gen.PromptTokens != 12 {
		t.Fatalf("stream generation %+v", gen)
	}
}

// TestGenerateReportsAContextRefusal checks that a prompt Ollama will not take
// is returned as ErrContextExceeded.
func TestGenerateReportsAContextRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "the prompt is longer than the context length currently available to the model",
		})
	}))
	t.Cleanup(srv.Close)

	_, err := New(srv.URL, "standard").Generate("hello")
	if err != ErrContextExceeded {
		t.Fatalf("got %v", err)
	}
}

// TestGenerateSendsConfiguredContext checks that a chosen window is repeated
// on a normal call, a short review, and a stream.
func TestGenerateSendsConfiguredContext(t *testing.T) {
	var got map[string]any
	srv := assistantOllama(t, &got, 4096)
	t.Cleanup(srv.Close)

	model := New(srv.URL, "standard")
	model.NumCtx = 2048
	if _, err := model.Generate("hello"); err != nil {
		t.Fatal(err)
	}
	options, _ := got["options"].(map[string]any)
	if options["num_ctx"] != float64(2048) {
		t.Fatalf("generate options %+v", got["options"])
	}

	if _, err := model.GenerateShort("hello"); err != nil {
		t.Fatal(err)
	}
	options, _ = got["options"].(map[string]any)
	if options["num_ctx"] != float64(2048) || options["num_predict"] != float64(8) {
		t.Fatalf("short options %+v", got["options"])
	}

	if _, err := model.GenerateStreamReply(nil, "hello", nil); err != nil {
		t.Fatal(err)
	}
	options, _ = got["options"].(map[string]any)
	if options["num_ctx"] != float64(2048) {
		t.Fatalf("stream options %+v", got["options"])
	}
}

// TestLoadAcceptsAnEmptyReply checks the documented load request.
func TestLoadAcceptsAnEmptyReply(t *testing.T) {
	var got map[string]any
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
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("json: %v", err)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":       "lfm3-audio",
			"response":    "",
			"done":        true,
			"done_reason": "load",
		})
	}))
	t.Cleanup(srv.Close)

	model := New(srv.URL, "lfm3-audio")
	model.NumCtx = 8192
	if err := model.Load(); err != nil {
		t.Fatal(err)
	}
	if got["prompt"] != "" {
		t.Fatalf("prompt %+v", got["prompt"])
	}
	options, _ := got["options"].(map[string]any)
	if options["num_ctx"] != float64(8192) {
		t.Fatalf("load options %+v", got["options"])
	}
	if _, ok := got["keep_alive"]; ok {
		t.Fatalf("standard load sent keep_alive %+v", got["keep_alive"])
	}
}

// TestUnloadAsksOllamaToDropTheModel checks the documented keep_alive 0 request.
func TestUnloadAsksOllamaToDropTheModel(t *testing.T) {
	var got map[string]any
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
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("json: %v", err)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":    "lfm3-audio",
			"response": "",
			"done":     true,
		})
	}))
	t.Cleanup(srv.Close)
	if err := New(srv.URL, "lfm3-audio").Unload(); err != nil {
		t.Fatal(err)
	}
	if got["keep_alive"] != float64(0) || got["prompt"] != "" {
		t.Fatalf("unload %+v", got)
	}
}

// TestLoadDecisionUsesSystemOne checks that a decision model is loaded on its own route.
func TestLoadDecisionUsesSystemOne(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		if r.URL.Path != "/v1/systemone" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "d1:3b",
			"answers": map[string]any{"ready": map[string]any{"noul": 0.9}},
		})
	}))
	t.Cleanup(srv.Close)

	if err := New(srv.URL, "d1:3b").LoadDecision(); err != nil {
		t.Fatal(err)
	}
	if path != "/v1/systemone" {
		t.Fatalf("path %s", path)
	}
}
