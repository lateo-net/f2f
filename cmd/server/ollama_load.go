//go:build linux

package main

import (
	"errors"
	"log"
	"os"
	"strconv"
	"strings"

	"f2f/internal/bot"
)

// applyOllamaNumCtxEnv applies optional context overrides.
// An absent variable leaves the JSON value. An unusable value is ignored.
func applyOllamaNumCtxEnv(cfg *Config) {
	cfg.OllamaNumCtx = envNumCtx("OLLAMA_NUM_CTX", cfg.OllamaNumCtx)
	cfg.OllamaExpertNumCtx = envNumCtx("OLLAMA_EXPERT_NUM_CTX", cfg.OllamaExpertNumCtx)
	cfg.OllamaDecisionNumCtx = envNumCtx("OLLAMA_DECISION_NUM_CTX", cfg.OllamaDecisionNumCtx)
	cfg.OllamaTranscribeNumCtx = envNumCtx("OLLAMA_TRANSCRIBE_NUM_CTX", cfg.OllamaTranscribeNumCtx)
}

// envNumCtx reads one context override. The accepted range matches the JSON keys.
func envNumCtx(name string, current int) int {
	value, ok := os.LookupEnv(name)
	if !ok {
		return current
	}
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		log.Printf("%s %q ignored", name, value)
		return current
	}
	if n == 0 {
		return 0
	}
	if n < bot.MinNumCtx || n > bot.MaxNumCtx {
		log.Printf("%s %d ignored: use 0 or %d to %d", name, n, bot.MinNumCtx, bot.MaxNumCtx)
		return current
	}
	return n
}

// applyOllamaContexts copies the configured windows onto the connectors.
// A later generate or transcription call repeats the same window, because
// Ollama reloads a model when the next request omits num_ctx.
func (s *Server) applyOllamaContexts(cfg Config) {
	if s.ollama != nil {
		s.ollama.NumCtx = cfg.OllamaNumCtx
	}
	if s.ollamaExpert != nil {
		s.ollamaExpert.NumCtx = cfg.OllamaExpertNumCtx
	}
	if s.ollamaDecision != nil {
		s.ollamaDecision.NumCtx = cfg.OllamaDecisionNumCtx
	}
	if s.ollamaTranscribe != nil {
		s.ollamaTranscribe.NumCtx = cfg.OllamaTranscribeNumCtx
	}
}

// preloadOllamaModels loads the standard model, then the other models that
// must be resident, one at a time. The HTTP server is already listening: a
// large load must not delay startup. The standard model is loaded even when
// its window is left to the endpoint, so the first chat or moderation call
// does not wait for that load. The expert model stays unloaded until a member
// asks for that profile: the first expert generation loads it, including when
// its window is left to the endpoint. The audio model stays unloaded until a
// participant checks the transcription box on the voice page. The decision
// model is loaded when configured: its own parameter already caps the window,
// and the System One route cannot send num_ctx.
func (s *Server) preloadOllamaModels() {
	s.preloadOne("standard", s.ollama, s.ollama != nil && s.ollama.Enabled(), false)
	s.preloadOne("decision", s.ollamaDecision, s.ollamaDecision != nil && s.ollamaDecision.Enabled(), true)
}

// preloadOne loads one connector and logs the result. A failure stays local to that model.
func (s *Server) preloadOne(role string, connector *bot.Connector, wanted bool, decision bool) {
	if !wanted || connector == nil || !connector.Enabled() {
		return
	}
	var err error
	if decision {
		err = connector.LoadDecision()
	} else {
		err = connector.Load()
		if errors.Is(err, bot.ErrGenerateUnsupported) {
			err = connector.LoadDecision()
		}
	}
	if err != nil {
		log.Printf("ollama %s model %s: load failed", role, connector.Model)
		return
	}
	if n := connector.LoadedContext(); n > 0 {
		log.Printf("ollama %s model %s loaded, context %d", role, connector.Model, n)
		return
	}
	log.Printf("ollama %s model %s loaded", role, connector.Model)
}
