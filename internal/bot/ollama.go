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
	"strings"
	"sync/atomic"
	"time"
)

// Connector talks to an optional Ollama instance.
type Connector struct {
	URL      string
	Model    string
	failures atomic.Int64
	lastErr  atomic.Value // string
	up       atomic.Bool  // true only after a successful probe or generation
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

// Up reports whether the endpoint has answered.
// A configured address that has not answered yet, or that last failed, is down.
func (c *Connector) Up() bool {
	return c.Enabled() && c.up.Load()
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

// NoteFailure marks the last attempt as failed.
// A later success clears it. Members are told only that the service failed, not this text.
func (c *Connector) NoteFailure(reason string) {
	if c == nil {
		return
	}
	c.failures.Add(1)
	c.up.Store(false)
	if strings.TrimSpace(reason) == "" {
		reason = "échec"
	}
	c.lastErr.Store(reason)
}

// noteOK clears a previous failure after a successful call.
func (c *Connector) noteOK() {
	if c == nil {
		return
	}
	c.up.Store(true)
	c.lastErr.Store("")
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
		c.NoteFailure(err.Error())
		log.Printf("ollama connection failure: %v (total: %d)", err, c.failures.Load())
		return "", err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		err := fmt.Errorf("ollama status %d", resp.StatusCode)
		c.NoteFailure(err.Error())
		log.Printf("ollama error: %v", err)
		return "", err
	}
	var out struct {
		Response string `json:"response"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		c.NoteFailure(err.Error())
		return "", err
	}
	c.noteOK()
	return out.Response, nil
}

// Healthy performs a lightweight reachability check against Ollama.
// A failure is stored for /status and is not logged here: the caller reports a change once.
func (c *Connector) Healthy() bool {
	if !c.Enabled() {
		return false
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(c.URL + "/api/tags")
	if err != nil {
		c.NoteFailure(err.Error())
		return false
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		c.NoteFailure(fmt.Sprintf("ollama status %d", resp.StatusCode))
		return false
	}
	c.noteOK()
	return true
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
