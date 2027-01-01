// Package bot provides an optional connector to an Ollama-compatible service.
// If no URL is configured, the bot remains present but without LLM capabilities.
package bot

// Optional Ollama connector. Basic slash commands work even without a model.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"mime/multipart"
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

// transcriptionTimeout bounds one speech-to-text call, including model load.
// A recording may last two hours and is transcribed in short clips, so this
// wait is longer than an expert generation.
const transcriptionTimeout = 32 * time.Minute

// maxTranscriptionResponse bounds the JSON transcript returned by Ollama.
const maxTranscriptionResponse = 1 << 20

// ErrContextExceeded means Ollama refused the prompt because it does not fit the loaded window.
var ErrContextExceeded = errors.New("ollama context exceeded")

var ollamaTransport = func() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	return transport
}()

// MaxNumCtx is the largest context window f2f will ask Ollama to load.
// It matches the declared maximum of the large models already used with this server.
const MaxNumCtx = 1 << 20

// MinNumCtx is the smallest configured window. A shorter request is refused
// because the assistant reserve alone already needs a few hundred tokens.
const MinNumCtx = 256

// Connector talks to an optional Ollama instance.
type Connector struct {
	URL       string
	Model     string
	NumCtx    int    // 0 leaves the window to Ollama; a positive value is sent on every native call
	KeepAlive string // empty leaves Ollama's own unload delay; the audio model sets this
	failures  atomic.Int64
	lastErr   atomic.Value // string
	up        atomic.Bool  // true only after a successful probe or generation
}

// Generation is one completed model reply and the token counts Ollama reported.
type Generation struct {
	Text         string
	PromptTokens int
	ReplyTokens  int
	DoneReason   string
}

// Cut reports whether the loaded window filled before the model finished.
// window is the context Ollama allocated. Zero means that size is unknown.
func (g Generation) Cut(window int) bool {
	reason := strings.ToLower(strings.TrimSpace(g.DoneReason))
	if reason == "length" || reason == "limit" {
		return true
	}
	if window > 0 && g.PromptTokens > 0 && g.PromptTokens+g.ReplyTokens >= window {
		return true
	}
	return false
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

// requestOptions copies extra generation options and adds num_ctx when this
// connector has a configured window. A later call that omitted num_ctx would
// reload the model at the endpoint default, so every native call repeats it.
func (c *Connector) requestOptions(extra map[string]any) map[string]any {
	if c == nil || (c.NumCtx <= 0 && len(extra) == 0) {
		return nil
	}
	options := make(map[string]any, len(extra)+1)
	for key, value := range extra {
		options[key] = value
	}
	if c.NumCtx > 0 {
		options["num_ctx"] = c.NumCtx
	}
	return options
}

// Generate sends a prompt and returns the model response.
// A zero NumCtx leaves the window to Ollama. The prompt is not silently truncated.
func (c *Connector) Generate(prompt string) (string, error) {
	gen, err := c.GenerateReply(prompt)
	return gen.Text, err
}

// GenerateReply sends a standard prompt and returns the reply with Ollama's token counts.
func (c *Connector) GenerateReply(prompt string) (Generation, error) {
	return c.generate(prompt, nil, defaultGenerationTimeout)
}

// GenerateLong allows time for an administrator-configured large model to load.
// The context window follows NumCtx, matching Generate.
func (c *Connector) GenerateLong(prompt string) (string, error) {
	gen, err := c.GenerateLongReply(prompt)
	return gen.Text, err
}

// GenerateLongReply sends an expert prompt and returns the reply with Ollama's token counts.
func (c *Connector) GenerateLongReply(prompt string) (Generation, error) {
	return c.generate(prompt, nil, longGenerationTimeout)
}

// GenerateStream returns text fragments as Ollama produces them.
func (c *Connector) GenerateStream(prompt string, onChunk func(string) error) (string, error) {
	return c.GenerateStreamContext(context.Background(), prompt, onChunk)
}

// GenerateStreamContext streams a completion and stops when the caller or model deadline ends.
func (c *Connector) GenerateStreamContext(parent context.Context, prompt string, onChunk func(string) error) (string, error) {
	gen, err := c.GenerateStreamReply(parent, prompt, onChunk)
	return gen.Text, err
}

// GenerateStreamReply streams a standard completion and returns Ollama's token counts.
func (c *Connector) GenerateStreamReply(parent context.Context, prompt string, onChunk func(string) error) (Generation, error) {
	return c.generateStream(parent, prompt, nil, defaultGenerationTimeout, onChunk)
}

// GenerateLongStream streams a response while allowing time for a large model to load.
func (c *Connector) GenerateLongStream(prompt string, onChunk func(string) error) (string, error) {
	return c.GenerateLongStreamContext(context.Background(), prompt, onChunk)
}

// GenerateLongStreamContext streams a long completion with caller cancellation and an eight-minute cap.
// The context window follows NumCtx, matching GenerateLong.
func (c *Connector) GenerateLongStreamContext(parent context.Context, prompt string, onChunk func(string) error) (string, error) {
	gen, err := c.GenerateLongStreamReply(parent, prompt, onChunk)
	return gen.Text, err
}

// GenerateLongStreamReply streams an expert completion and returns Ollama's token counts.
func (c *Connector) GenerateLongStreamReply(parent context.Context, prompt string, onChunk func(string) error) (Generation, error) {
	return c.generateStream(parent, prompt, nil, longGenerationTimeout, onChunk)
}

// GenerateShort asks for a few tokens at temperature zero.
// Text review uses it so a small model answers YES or NO instead of a paragraph.
func (c *Connector) GenerateShort(prompt string) (string, error) {
	gen, err := c.generate(prompt, map[string]any{
		"temperature": 0,
		"num_predict": 8,
	}, shortGenerationTimeout)
	return gen.Text, err
}

// generate posts one completion. options is omitted when empty.
// truncate and shift stay false so a prompt or a reply that does not fit is reported
// instead of being cut without a trace.
func (c *Connector) generate(prompt string, options map[string]any, timeout time.Duration) (Generation, error) {
	if !c.Enabled() {
		return Generation{}, fmt.Errorf("ollama disabled")
	}
	body := map[string]any{
		"model":    c.Model,
		"prompt":   prompt,
		"stream":   false,
		"truncate": false,
		"shift":    false,
	}
	if options = c.requestOptions(options); len(options) > 0 {
		body["options"] = options
	}
	c.applyKeepAlive(body)
	b, err := json.Marshal(body)
	if err != nil {
		return Generation{}, fmt.Errorf("encode ollama request: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/api/generate", bytes.NewReader(b))
	if err != nil {
		return Generation{}, fmt.Errorf("build ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient(timeout).Do(req)
	if err != nil {
		c.NoteFailure("request failed")
		log.Printf("ollama request failed (%T, total: %d)", err, c.failures.Load())
		return Generation{}, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaResponse+1))
	if err != nil {
		c.NoteFailure("response read failed")
		return Generation{}, fmt.Errorf("read ollama response: %w", err)
	}
	if len(respBody) > maxOllamaResponse {
		c.NoteFailure("response too large")
		return Generation{}, fmt.Errorf("ollama response too large")
	}
	if resp.StatusCode != 200 {
		if contextExceededBody(respBody) {
			return Generation{}, ErrContextExceeded
		}
		err := fmt.Errorf("ollama status %d", resp.StatusCode)
		c.NoteFailure(err.Error())
		log.Printf("ollama error: %v", err)
		return Generation{}, err
	}
	var out struct {
		Response        string `json:"response"`
		Error           string `json:"error"`
		DoneReason      string `json:"done_reason"`
		PromptEvalCount int    `json:"prompt_eval_count"`
		EvalCount       int    `json:"eval_count"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		c.NoteFailure("invalid response")
		return Generation{}, fmt.Errorf("invalid ollama response: %w", err)
	}
	if strings.TrimSpace(out.Error) != "" {
		if contextExceededMessage(out.Error) {
			return Generation{}, ErrContextExceeded
		}
		c.NoteFailure("engine returned an error")
		return Generation{}, fmt.Errorf("ollama generation failed")
	}
	if strings.TrimSpace(out.Response) == "" {
		c.NoteFailure("empty response")
		return Generation{}, fmt.Errorf("ollama returned an empty response")
	}
	c.noteOK()
	return Generation{
		Text:         out.Response,
		PromptTokens: out.PromptEvalCount,
		ReplyTokens:  out.EvalCount,
		DoneReason:   out.DoneReason,
	}, nil
}

// contextExceededBody reports an Ollama error body that says the prompt does not fit.
func contextExceededBody(body []byte) bool {
	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return contextExceededMessage(string(body))
	}
	return contextExceededMessage(out.Error)
}

// contextExceededMessage recognizes the refusals Ollama returns when truncate is false.
func contextExceededMessage(msg string) bool {
	lower := strings.ToLower(msg)
	if !strings.Contains(lower, "context") {
		return false
	}
	return strings.Contains(lower, "exceed") || strings.Contains(lower, "longer") || strings.Contains(lower, "length")
}

// generateStream decodes Ollama's newline-delimited chunks and stops at its deadline.
// options is omitted when empty, so a standard call keeps the endpoint defaults.
// truncate and shift stay false, matching generate.
func (c *Connector) generateStream(parent context.Context, prompt string, options map[string]any, timeout time.Duration, onChunk func(string) error) (Generation, error) {
	if !c.Enabled() {
		return Generation{}, fmt.Errorf("ollama disabled")
	}
	payload := map[string]any{
		"model":    c.Model,
		"prompt":   prompt,
		"stream":   true,
		"truncate": false,
		"shift":    false,
	}
	if options = c.requestOptions(options); len(options) > 0 {
		payload["options"] = options
	}
	c.applyKeepAlive(payload)
	body, err := json.Marshal(payload)
	if err != nil {
		return Generation{}, fmt.Errorf("encode ollama request: %w", err)
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/api/generate", bytes.NewReader(body))
	if err != nil {
		return Generation{}, fmt.Errorf("build ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient(timeout).Do(req)
	if err != nil {
		c.NoteFailure("request failed")
		log.Printf("ollama stream failed (%T, total: %d)", err, c.failures.Load())
		return Generation{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxOllamaResponse+1))
		if contextExceededBody(errBody) {
			return Generation{}, ErrContextExceeded
		}
		c.NoteFailure(fmt.Sprintf("ollama status %d", resp.StatusCode))
		return Generation{}, fmt.Errorf("ollama status %d", resp.StatusCode)
	}
	var output strings.Builder
	decoder := json.NewDecoder(io.LimitReader(resp.Body, maxOllamaResponse+1))
	done := false
	gen := Generation{}
	for {
		var item struct {
			Response        string `json:"response"`
			Error           string `json:"error"`
			Done            bool   `json:"done"`
			DoneReason      string `json:"done_reason"`
			PromptEvalCount int    `json:"prompt_eval_count"`
			EvalCount       int    `json:"eval_count"`
		}
		if err := decoder.Decode(&item); err == io.EOF {
			break
		} else if err != nil {
			c.NoteFailure("invalid stream response")
			gen.Text = output.String()
			return gen, fmt.Errorf("decode ollama stream: %w", err)
		}
		if item.Error != "" {
			if contextExceededMessage(item.Error) {
				gen.Text = output.String()
				return gen, ErrContextExceeded
			}
			c.NoteFailure("engine returned an error")
			gen.Text = output.String()
			return gen, fmt.Errorf("ollama generation failed")
		}
		if item.Response != "" {
			if output.Len()+len(item.Response) > maxOllamaResponse {
				c.NoteFailure("response too large")
				gen.Text = output.String()
				return gen, fmt.Errorf("ollama response too large")
			}
			output.WriteString(item.Response)
			if onChunk != nil {
				if err := onChunk(item.Response); err != nil {
					gen.Text = output.String()
					return gen, err
				}
			}
		}
		if item.Done {
			done = true
			gen.DoneReason = item.DoneReason
			gen.PromptTokens = item.PromptEvalCount
			gen.ReplyTokens = item.EvalCount
			break
		}
	}
	gen.Text = output.String()
	if !done {
		c.NoteFailure("incomplete stream")
		return gen, fmt.Errorf("ollama stream ended before completion")
	}
	if strings.TrimSpace(gen.Text) == "" {
		c.NoteFailure("empty response")
		return Generation{}, fmt.Errorf("ollama returned an empty response")
	}
	c.noteOK()
	return gen, nil
}

// Transcribe sends one WAV recording to the speech model.
// language is an optional ISO 639-1 tag such as fr. The audio and the transcript
// are not logged. An empty transcript is treated as a failure.
// A configured NumCtx uses the native chat route, because the transcription
// route cannot repeat num_ctx and would reload the model at the endpoint default.
func (c *Connector) Transcribe(wav []byte, language string) (string, error) {
	if !c.Enabled() {
		return "", fmt.Errorf("ollama is not configured")
	}
	if c.NumCtx > 0 {
		return c.transcribeWithContext(wav, language)
	}
	if len(wav) == 0 {
		return "", fmt.Errorf("empty audio")
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("model", c.Model); err != nil {
		return "", err
	}
	if err := form.WriteField("response_format", "json"); err != nil {
		return "", err
	}
	language = strings.TrimSpace(language)
	if language != "" {
		if err := form.WriteField("language", language); err != nil {
			return "", err
		}
	}
	part, err := form.CreateFormFile("file", "session.wav")
	if err != nil {
		return "", err
	}
	if _, err := part.Write(wav); err != nil {
		return "", err
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), transcriptionTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/v1/audio/transcriptions", &body)
	if err != nil {
		return "", fmt.Errorf("build transcription request: %w", err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := httpClient(transcriptionTimeout).Do(req)
	if err != nil {
		c.NoteFailure("transcription request failed")
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTranscriptionResponse+1))
	if err != nil {
		c.NoteFailure("transcription response read failed")
		return "", fmt.Errorf("read transcription response: %w", err)
	}
	if len(raw) > maxTranscriptionResponse {
		c.NoteFailure("transcription response too large")
		return "", fmt.Errorf("transcription response too large")
	}
	if resp.StatusCode != http.StatusOK {
		c.NoteFailure(fmt.Sprintf("transcription status %d", resp.StatusCode))
		return "", fmt.Errorf("transcription status %d", resp.StatusCode)
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		c.NoteFailure("invalid transcription response")
		return "", fmt.Errorf("invalid transcription response")
	}
	text := strings.TrimSpace(parsed.Text)
	if text == "" {
		c.NoteFailure("empty transcription")
		return "", fmt.Errorf("empty transcription")
	}
	c.noteOK()
	return text, nil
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

// LoadedContext reads the context window Ollama allocated to this model.
// Zero means the model is not loaded, or the endpoint did not report a window.
func (c *Connector) LoadedContext() int {
	if !c.Enabled() {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/api/ps", nil)
	if err != nil {
		return 0
	}
	resp, err := httpClient(750 * time.Millisecond).Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOllamaPSResponse+1))
	if err != nil || len(body) > maxOllamaPSResponse {
		return 0
	}
	var result struct {
		Models []struct {
			Name          string `json:"name"`
			Model         string `json:"model"`
			ContextLength int    `json:"context_length"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &result); err != nil || len(result.Models) > 64 {
		return 0
	}
	for _, model := range result.Models {
		if ollamaModelMatches(c.Model, model.Name) || ollamaModelMatches(c.Model, model.Model) {
			if model.ContextLength > 0 {
				return model.ContextLength
			}
		}
	}
	return 0
}

// BuildPrompt creates a contextual prompt for the f2f assistant.
// documentation is the matching sections in full, or empty when none matched.
// The assistant stays general: the sections are context for questions about f2f,
// and a missing passage must not turn every other subject back to the guides.
// The name is stated here because the model otherwise expands f2f as face to face.
func BuildPrompt(communityShort, history, userMsg, documentation string) string {
	return formatPrompt(communityShort, history, userMsg, documentation, "Réponds brièvement, dans la langue du message.")
}

// BuildExpertPrompt creates the same assistant prompt, and asks for a complete answer.
// The expert model is chosen for a fuller reply, so the brief-answer line stays off.
func BuildExpertPrompt(communityShort, history, userMsg, documentation string) string {
	return formatPrompt(communityShort, history, userMsg, documentation, "Réponds de façon complète, dans la langue du message.")
}

// formatPrompt fills the shared assistant instructions and the closing reply rule.
func formatPrompt(communityShort, history, userMsg, documentation, replyRule string) string {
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
%s`, communityShort, docs, history, userMsg, replyRule)
}
