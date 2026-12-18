// Package bot provides an optional connector to an Ollama-compatible service.
// If no URL is configured, the bot remains present but without LLM capabilities.
package bot

// Optional Ollama connector. Basic slash commands work even without a model.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

const maxOllamaResponse = 8 << 20
const maxOllamaTagsResponse = 4 << 20
const maxOllamaPSResponse = 1 << 20

// defaultGenerationTimeout bounds a standard model call.
const defaultGenerationTimeout = 4 * time.Minute

// longGenerationTimeout bounds an expert call, including the time to load the model.
const longGenerationTimeout = 8 * time.Minute

// shortGenerationTimeout bounds a wall review. It stays under a full generation.
const shortGenerationTimeout = 128 * time.Second

var ollamaTransport = func() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	return transport
}()

// Connector talks to an optional Ollama instance.
type Connector struct {
	URL      string
	Model    string
	failures atomic.Int64
	lastErr  atomic.Value // string
	up       atomic.Bool  // true only after a successful probe or generation
}

// New builds a connector. An empty model name falls back to ministral-3:3b.
// The server config replaces that name; a test machine can name a smaller model.
func New(url, model string) *Connector {
	url = strings.TrimRight(strings.TrimSpace(url), "/")
	model = strings.TrimSpace(model)
	if model == "" {
		model = "ministral-3:3b"
	}
	return &Connector{URL: url, Model: model}
}

// Enabled reports whether an Ollama URL is configured.
func (c *Connector) Enabled() bool {
	return c != nil && c.URL != ""
}

// Up reports whether the endpoint answered and listed the selected default model.
// A configured model that has not yet been verified or that last failed is down.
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

// httpClient shares pooled connections while applying a deadline to each operation.
func httpClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: ollamaTransport, Timeout: timeout}
}

// ollamaModelMatches accepts an exact tag or Ollama's implicit latest tag.
func ollamaModelMatches(configured, listed string) bool {
	configured = strings.ToLower(strings.TrimSpace(configured))
	listed = strings.ToLower(strings.TrimSpace(listed))
	configured = strings.TrimSuffix(configured, ":latest")
	listed = strings.TrimSuffix(listed, ":latest")
	return configured == listed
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
	return c.generate(prompt, nil, defaultGenerationTimeout)
}

// GenerateLong allows time for an administrator-configured large model to load.
func (c *Connector) GenerateLong(prompt string) (string, error) {
	return c.generate(prompt, nil, longGenerationTimeout)
}

// GenerateStream returns text fragments as Ollama produces them.
func (c *Connector) GenerateStream(prompt string, onChunk func(string) error) (string, error) {
	return c.GenerateStreamContext(context.Background(), prompt, onChunk)
}

// GenerateStreamContext streams a completion and stops when the caller or model deadline ends.
func (c *Connector) GenerateStreamContext(parent context.Context, prompt string, onChunk func(string) error) (string, error) {
	return c.generateStream(parent, prompt, defaultGenerationTimeout, onChunk)
}

// GenerateLongStream streams a response while allowing time for a large model to load.
func (c *Connector) GenerateLongStream(prompt string, onChunk func(string) error) (string, error) {
	return c.GenerateLongStreamContext(context.Background(), prompt, onChunk)
}

// GenerateLongStreamContext streams a long completion with caller cancellation and an eight-minute cap.
func (c *Connector) GenerateLongStreamContext(parent context.Context, prompt string, onChunk func(string) error) (string, error) {
	return c.generateStream(parent, prompt, longGenerationTimeout, onChunk)
}

// GenerateShort asks for a few tokens at temperature zero.
// Text review uses it so a small model answers YES or NO instead of a paragraph.
func (c *Connector) GenerateShort(prompt string) (string, error) {
	return c.generate(prompt, map[string]any{
		"temperature": 0,
		"num_predict": 8,
	}, shortGenerationTimeout)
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
	b, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("encode ollama request: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/api/generate", bytes.NewReader(b))
	if err != nil {
		return "", fmt.Errorf("build ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient(timeout).Do(req)
	if err != nil {
		c.NoteFailure("request failed")
		log.Printf("ollama request failed (%T, total: %d)", err, c.failures.Load())
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		err := fmt.Errorf("ollama status %d", resp.StatusCode)
		c.NoteFailure(err.Error())
		log.Printf("ollama error: %v", err)
		return "", err
	}
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaResponse+1))
	if err != nil {
		c.NoteFailure("response read failed")
		return "", fmt.Errorf("read ollama response: %w", err)
	}
	if len(respBody) > maxOllamaResponse {
		c.NoteFailure("response too large")
		return "", fmt.Errorf("ollama response too large")
	}
	var out struct {
		Response string `json:"response"`
		Error    string `json:"error"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		c.NoteFailure("invalid response")
		return "", fmt.Errorf("invalid ollama response: %w", err)
	}
	if strings.TrimSpace(out.Error) != "" {
		c.NoteFailure("engine returned an error")
		return "", fmt.Errorf("ollama generation failed")
	}
	if strings.TrimSpace(out.Response) == "" {
		c.NoteFailure("empty response")
		return "", fmt.Errorf("ollama returned an empty response")
	}
	c.noteOK()
	return out.Response, nil
}

// generateStream decodes Ollama's newline-delimited chunks and stops at its deadline.
func (c *Connector) generateStream(parent context.Context, prompt string, timeout time.Duration, onChunk func(string) error) (string, error) {
	if !c.Enabled() {
		return "", fmt.Errorf("ollama disabled")
	}
	body, err := json.Marshal(map[string]any{"model": c.Model, "prompt": prompt, "stream": true})
	if err != nil {
		return "", fmt.Errorf("encode ollama request: %w", err)
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/api/generate", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("build ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient(timeout).Do(req)
	if err != nil {
		c.NoteFailure("request failed")
		log.Printf("ollama stream failed (%T, total: %d)", err, c.failures.Load())
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		c.NoteFailure(fmt.Sprintf("ollama status %d", resp.StatusCode))
		return "", fmt.Errorf("ollama status %d", resp.StatusCode)
	}
	var output strings.Builder
	decoder := json.NewDecoder(io.LimitReader(resp.Body, maxOllamaResponse+1))
	done := false
	for {
		var item struct {
			Response string `json:"response"`
			Error    string `json:"error"`
			Done     bool   `json:"done"`
		}
		if err := decoder.Decode(&item); err == io.EOF {
			break
		} else if err != nil {
			c.NoteFailure("invalid stream response")
			return output.String(), fmt.Errorf("decode ollama stream: %w", err)
		}
		if item.Error != "" {
			c.NoteFailure("engine returned an error")
			return output.String(), fmt.Errorf("ollama generation failed")
		}
		if item.Response != "" {
			if output.Len()+len(item.Response) > maxOllamaResponse {
				c.NoteFailure("response too large")
				return output.String(), fmt.Errorf("ollama response too large")
			}
			output.WriteString(item.Response)
			if onChunk != nil {
				if err := onChunk(item.Response); err != nil {
					return output.String(), err
				}
			}
		}
		if item.Done {
			done = true
			break
		}
	}
	if !done {
		c.NoteFailure("incomplete stream")
		return output.String(), fmt.Errorf("ollama stream ended before completion")
	}
	if strings.TrimSpace(output.String()) == "" {
		c.NoteFailure("empty response")
		return "", fmt.Errorf("ollama returned an empty response")
	}
	c.noteOK()
	return output.String(), nil
}

// Healthy checks that Ollama answers and lists the configured model tag.
// A failure is stored for /status and is not logged here: the caller reports a change once.
func (c *Connector) Healthy() bool {
	if !c.Enabled() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/api/tags", nil)
	if err != nil {
		c.NoteFailure("invalid endpoint")
		return false
	}
	resp, err := httpClient(5 * time.Second).Do(req)
	if err != nil {
		c.NoteFailure(err.Error())
		return false
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		c.NoteFailure(fmt.Sprintf("ollama status %d", resp.StatusCode))
		return false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaTagsResponse+1))
	resp.Body.Close()
	if err != nil {
		c.NoteFailure("model list could not be read")
		return false
	}
	if len(body) > maxOllamaTagsResponse {
		c.NoteFailure("model list too large")
		return false
	}
	var tags struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &tags); err != nil {
		c.NoteFailure("invalid model list")
		return false
	}
	for _, item := range tags.Models {
		if ollamaModelMatches(c.Model, item.Name) || ollamaModelMatches(c.Model, item.Model) {
			c.noteOK()
			return true
		}
	}
	c.NoteFailure("configured model is not installed")
	return false
}

// LoadedGPUUsage reads Ollama's reported VRAM allocation for currently loaded models.
// It returns false when the compatible endpoint does not expose usable /api/ps data.
func (c *Connector) LoadedGPUUsage(ctx context.Context) (usedBytes int64, models int, ok bool) {
	if !c.Enabled() {
		return 0, 0, false
	}
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/api/ps", nil)
	if err != nil {
		return 0, 0, false
	}
	resp, err := httpClient(750 * time.Millisecond).Do(req)
	if err != nil {
		return 0, 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, 0, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaPSResponse+1))
	if err != nil || len(body) > maxOllamaPSResponse {
		return 0, 0, false
	}
	var result struct {
		Models []struct {
			SizeVRAM *int64 `json:"size_vram"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &result); err != nil || len(result.Models) > 64 {
		return 0, 0, false
	}
	for _, model := range result.Models {
		if model.SizeVRAM == nil || *model.SizeVRAM < 0 || usedBytes > math.MaxInt64-*model.SizeVRAM {
			return 0, 0, false
		}
		usedBytes += *model.SizeVRAM
	}
	return usedBytes, len(result.Models), true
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
