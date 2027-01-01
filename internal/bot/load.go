package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ErrGenerateUnsupported means the model cannot be loaded through /api/generate.
// Decision models use this path: they answer on /v1/systemone instead.
var ErrGenerateUnsupported = fmt.Errorf("ollama model does not support generate")

// loadTimeout bounds a model load. A large expert model can take several minutes.
const loadTimeout = 8 * time.Minute

// Load asks Ollama to load this model and keep the configured context window.
// An empty prompt is the documented load request. The empty reply is success.
func (c *Connector) Load() error {
	if !c.Enabled() {
		return fmt.Errorf("ollama disabled")
	}
	body := map[string]any{
		"model":  c.Model,
		"prompt": "",
		"stream": false,
	}
	if options := c.requestOptions(nil); len(options) > 0 {
		body["options"] = options
	}
	c.applyKeepAlive(body)
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode ollama load: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/api/generate", bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build ollama load: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient(loadTimeout).Do(req)
	if err != nil {
		c.NoteFailure("load request failed")
		return err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaResponse+1))
	if err != nil {
		c.NoteFailure("load response read failed")
		return fmt.Errorf("read ollama load: %w", err)
	}
	if len(respBody) > maxOllamaResponse {
		c.NoteFailure("load response too large")
		return fmt.Errorf("ollama load response too large")
	}
	if resp.StatusCode != http.StatusOK {
		if generateUnsupported(respBody) {
			return ErrGenerateUnsupported
		}
		c.NoteFailure(fmt.Sprintf("ollama status %d", resp.StatusCode))
		return fmt.Errorf("ollama status %d", resp.StatusCode)
	}
	var out struct {
		Error      string `json:"error"`
		Done       bool   `json:"done"`
		DoneReason string `json:"done_reason"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		c.NoteFailure("invalid load response")
		return fmt.Errorf("invalid ollama load response: %w", err)
	}
	if strings.TrimSpace(out.Error) != "" {
		if generateUnsupported(respBody) {
			return ErrGenerateUnsupported
		}
		c.NoteFailure("engine returned an error")
		return fmt.Errorf("ollama load failed")
	}
	if !out.Done && !strings.EqualFold(out.DoneReason, "load") {
		c.NoteFailure("incomplete load")
		return fmt.Errorf("ollama load ended before completion")
	}
	c.noteOK()
	return nil
}

// LoadDecision loads a System One model with one short decision request.
// /v1/systemone does not accept num_ctx: Ollama keeps the model parameter,
// then the daemon default. The answer is discarded and is not logged.
func (c *Connector) LoadDecision() error {
	if !c.Enabled() {
		return fmt.Errorf("ollama disabled")
	}
	body := map[string]any{
		"model": c.Model,
		"state": "f2f",
		"questions": map[string]any{
			"ready": map[string]any{
				"type":         "noul",
				"instructions": "Is this a load check?",
			},
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode decision load: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/v1/systemone", bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build decision load: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient(loadTimeout).Do(req)
	if err != nil {
		c.NoteFailure("decision load request failed")
		return err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaResponse+1))
	if err != nil {
		c.NoteFailure("decision load response read failed")
		return fmt.Errorf("read decision load: %w", err)
	}
	if len(respBody) > maxOllamaResponse {
		c.NoteFailure("decision load response too large")
		return fmt.Errorf("decision load response too large")
	}
	if resp.StatusCode != http.StatusOK {
		c.NoteFailure(fmt.Sprintf("decision load status %d", resp.StatusCode))
		return fmt.Errorf("decision load status %d", resp.StatusCode)
	}
	var out struct {
		Error   string         `json:"error"`
		Answers map[string]any `json:"answers"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		c.NoteFailure("invalid decision load response")
		return fmt.Errorf("invalid decision load response: %w", err)
	}
	if strings.TrimSpace(out.Error) != "" || len(out.Answers) == 0 {
		c.NoteFailure("decision load failed")
		return fmt.Errorf("decision load failed")
	}
	c.noteOK()
	return nil
}

// applyKeepAlive asks Ollama to keep this model for the connector delay.
// An empty delay leaves the endpoint default, which unloads an idle model sooner.
func (c *Connector) applyKeepAlive(body map[string]any) {
	if c == nil || body == nil || strings.TrimSpace(c.KeepAlive) == "" {
		return
	}
	body["keep_alive"] = c.KeepAlive
}

// Unload asks Ollama to drop this model now. A model that cannot use
// /api/generate is released on /api/chat instead. The reply is discarded.
func (c *Connector) Unload() error {
	if !c.Enabled() {
		return fmt.Errorf("ollama disabled")
	}
	err := c.unloadGenerate()
	if errors.Is(err, ErrGenerateUnsupported) {
		return c.unloadChat()
	}
	return err
}

// unloadGenerate releases the model with the documented empty generate request.
func (c *Connector) unloadGenerate() error {
	return c.unloadAt("/api/generate", map[string]any{
		"model":      c.Model,
		"prompt":     "",
		"stream":     false,
		"keep_alive": 0,
	})
}

// unloadChat releases a model that does not answer /api/generate.
func (c *Connector) unloadChat() error {
	return c.unloadAt("/api/chat", map[string]any{
		"model":      c.Model,
		"messages":   []any{},
		"stream":     false,
		"keep_alive": 0,
	})
}

// unloadAt posts one unload request and treats a completed empty reply as success.
func (c *Connector) unloadAt(path string, body map[string]any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode ollama unload: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 32*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+path, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build ollama unload: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient(32 * time.Second).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaResponse+1))
	if err != nil {
		return fmt.Errorf("read ollama unload: %w", err)
	}
	if len(respBody) > maxOllamaResponse {
		return fmt.Errorf("ollama unload response too large")
	}
	if resp.StatusCode != http.StatusOK {
		if generateUnsupported(respBody) {
			return ErrGenerateUnsupported
		}
		return fmt.Errorf("ollama unload status %d", resp.StatusCode)
	}
	if generateUnsupported(respBody) {
		return ErrGenerateUnsupported
	}
	return nil
}

// generateUnsupported reports Ollama's refusal of /api/generate for this model.
func generateUnsupported(body []byte) bool {
	return strings.Contains(strings.ToLower(string(body)), "does not support generate")
}
