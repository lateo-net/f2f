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

// New builds a connector. An empty model name falls back to gemma4:e4b.
// The server config replaces that name; a test machine can name a smaller model.
func New(url, model string) *Connector {
	if model == "" {
		model = "gemma4:e4b"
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
// The body stays model, prompt, and stream, so the assistant is not given sampling options.
func (c *Connector) Generate(prompt string) (string, error) {
	return c.generate(prompt, nil, 30*time.Second)
}

// GenerateLong allows time for an administrator-configured large model to load.
func (c *Connector) GenerateLong(prompt string) (string, error) {
	return c.generate(prompt, nil, 5*time.Minute)
}

// GenerateShort asks for a few tokens at temperature zero.
// Text review uses it so a small model answers YES or NO instead of a paragraph.
func (c *Connector) GenerateShort(prompt string) (string, error) {
	return c.generate(prompt, map[string]any{
		"temperature": 0,
		"num_predict": 8,
	}, 30*time.Second)
}

// generate posts one completion. options is omitted when empty.
func (c *Connector) generate(prompt string, options map[string]any, timeout time.Duration) (string, error) {
	if !c.Enabled() {
		return "", fmt.Errorf("ollama disabled")
	}
	body := map[string]any{
		"model":  c.Model,
		"prompt": prompt,
		"stream": false,
	}
	if len(options) > 0 {
		body["options"] = options
	}
	b, _ := json.Marshal(body)
	client := &http.Client{Timeout: timeout}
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
// documentation is the matching sections in full, or empty when none matched.
// The assistant stays general: the sections are context for questions about f2f,
// and a missing passage must not turn every other subject back to the guides.
// The name is stated here because the model otherwise expands f2f as face to face.
func BuildPrompt(communityShort, history, userMsg, documentation string) string {
	docs := strings.TrimSpace(documentation)
	if docs == "" {
		docs = "(aucun passage correspondant)"
	}
	return fmt.Sprintf(`Tu es un assistant général et amical. Tu parles de n'importe quel sujet.
f2f signifie friend to friend (d'ami à ami), pas face to face.
La documentation ci-dessous sert quand la question concerne f2f. Pour f2f, n'invente pas de commande ni de réglage : s'ils n'y sont pas, dis-le et oriente vers /help ou l'onglet Documentation. Pour un autre sujet, réponds sans ramener la conversation vers f2f.
Tu ne révèles pas de chemin du serveur, de jeton, ni de secret.
Communauté: %s
Documentation:
%s
Historique récent:
%s
Utilisateur: %s
Réponds brièvement, dans la langue du message.`, communityShort, docs, history, userMsg)
}
