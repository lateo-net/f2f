// Package bot provides an optional, experimental connector to Ollama.
// If no URL is configured, the bot remains present but without LLM capabilities.
package bot

// Optional Ollama connector. Basic slash commands work even without a model.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync/atomic"
	"time"
)

// Connector talks to an optional Ollama instance.
type Connector struct {
	URL      string
	Model    string
	failures atomic.Int64
	lastErr  atomic.Value // string
}

func New(url, model string) *Connector {
	if model == "" {
		model = "llama3.2"
	}
	return &Connector{URL: url, Model: model}
}

// Enabled reports whether an Ollama URL is configured.
func (c *Connector) Enabled() bool {
	return c != nil && c.URL != ""
}

func (c *Connector) Failures() int64 {
	if c == nil {
		return 0
	}
	return c.failures.Load()
}

func (c *Connector) LastError() string {
	if c == nil || c.lastErr.Load() == nil {
		return ""
	}
	return c.lastErr.Load().(string)
}

// Generate sends a prompt and returns the model response.
func (c *Connector) Generate(prompt string) (string, error) {
	if !c.Enabled() {
		return "", fmt.Errorf("ollama disabled")
	}
	body := map[string]any{
		"model":  c.Model,
		"prompt": prompt,
		"stream": false,
	}
	b, _ := json.Marshal(body)
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Post(c.URL+"/api/generate", "application/json", bytes.NewReader(b))
	if err != nil {
		c.failures.Add(1)
		c.lastErr.Store(err.Error())
		log.Printf("ollama connection failure: %v (total: %d)", err, c.failures.Load())
		return "", err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		err := fmt.Errorf("ollama status %d", resp.StatusCode)
		c.failures.Add(1)
		c.lastErr.Store(err.Error())
		log.Printf("ollama error: %v", err)
		return "", err
	}
	var out struct {
		Response string `json:"response"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return "", err
	}
	return out.Response, nil
}

// Healthy performs a lightweight reachability check against Ollama.
func (c *Connector) Healthy() bool {
	if !c.Enabled() {
		return false
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(c.URL + "/api/tags")
	if err != nil {
		c.failures.Add(1)
		c.lastErr.Store(err.Error())
		log.Printf("ollama health check failed: %v", err)
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// BuildPrompt creates a contextual prompt for the f2f assistant.
func BuildPrompt(communityShort, history, userMsg string) string {
	return fmt.Sprintf(`Tu es l'assistant f2f, permanent et amical. Tu aides surtout avec l'application (communautés, fichiers, chat, connexions) mais tu peux discuter de tout.
Communauté: %s
Historique récent:
%s
Utilisateur: %s
Réponds de façon concise.`, communityShort, history, userMsg)
}
