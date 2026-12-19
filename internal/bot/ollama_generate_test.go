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

// TestAssistantGenerateLeavesContextToOllama checks that neither profile sends
// num_ctx, and that both refuse a silent truncation.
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
