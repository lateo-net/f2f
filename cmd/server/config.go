//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"f2f/internal/blocklist"
	"f2f/internal/bot"
	"f2f/internal/protocol"
	"f2f/internal/update"
)

type Config struct {
	Listen                 string         `json:"listen"`
	DB                     string         `json:"db"`
	OllamaURL              string         `json:"ollama_url"`
	OllamaModel            string         `json:"ollama_model"`
	OllamaExpertModel      string         `json:"ollama_expert_model,omitempty"`
	OllamaDecisionModel    string         `json:"ollama_decision_model,omitempty"`
	OllamaTranscribeModel  string         `json:"ollama_transcribe_model"`   // speech model; omitted or empty disables transcription
	OllamaNumCtx           int            `json:"ollama_num_ctx"`            // standard window; 0 leaves the choice to the endpoint
	OllamaExpertNumCtx     int            `json:"ollama_expert_num_ctx"`     // expert window; 0 leaves the choice to the endpoint
	OllamaDecisionNumCtx   int            `json:"ollama_decision_num_ctx"`   // recorded decision window; the System One route does not apply it
	OllamaTranscribeNumCtx int            `json:"ollama_transcribe_num_ctx"` // speech window; 0 leaves the choice to the endpoint
	ModLevel               string         `json:"mod_level"`
	ModPrompt              string         `json:"mod_prompt"`
	IndexTTLHours          int            `json:"index_ttl_hours"`
	MaxClients             int            `json:"max_clients"`              // clients, and therefore indexes, allowed in one community
	MaxIndexKiB            int            `json:"max_index_kib"`            // encrypted file index, in KiB; 0 keeps the default
	MaxWallRecordKiB       int            `json:"max_wall_record_kib"`      // one encrypted wall record, in KiB; 0 keeps the default
	MaxWallChainKiB        int            `json:"max_wall_chain_kib"`       // one community wall chain, in KiB; 0 keeps the default
	MaxWallRecords         int            `json:"max_wall_records"`         // wall records kept for one community; 0 keeps the default
	MetricsIntervalMinutes int            `json:"metrics_interval_minutes"` // sample period; must be a positive multiple of 8
	AllowCreate            bool           `json:"allow_create"`
	CommunityItems         bool           `json:"community_items"`
	SilenceMinutes         int            `json:"silence_minutes"`
	ReviewReported         bool           `json:"review_reported"`
	FilterWords            bool           `json:"filter_words"`     // chat word lists; preset true, so only an explicit false turns them off
	AllowPrivate           bool           `json:"allow_private"`    // false by default; RFC1918 ranges require explicit opt-in
	AllowLoopback          bool           `json:"allow_loopback"`   // direct loopback clients are allowed only when explicitly enabled
	AllowHooks             bool           `json:"allow_hooks"`      // forge webhooks; preset true, so only an explicit false turns them off
	AllowTranscribe        bool           `json:"allow_transcribe"` // session transcription; preset true, a model is still required
	AllowFiles             bool           `json:"allow_files"`      // file search and sharing; preset true, so only an explicit false turns them off
	PersistIndexes         bool           `json:"persist_indexes"`  // default false (in-memory preferred)
	Blocklist              string         `json:"blocklist"`
	Blocklists             []string       `json:"blocklists"`
	IPWhitelist            []string       `json:"ip_whitelist,omitempty"`
	AutoBluetackL1         bool           `json:"auto_bluetack_level1"`
	Terms                  string         `json:"terms"` // public terms; omitted uses defaultTerms, empty disables them
	ProxyToken             string         `json:"proxy_token,omitempty"`
	ClientPorts            []string       `json:"client_ports,omitempty"`        // peer ports clients may use; empty means any
	VoiceRoomMetadata      string         `json:"voice_room_metadata,omitempty"` // client, hybrid, or server room roster policy
	ThemeModerators        []string       `json:"theme_moderators,omitempty"`    // peer ids allowed to ignore or remove a reported theme
	ClientUpdates          *update.Config `json:"client_updates,omitempty"`
	ServerUpdates          *update.Config `json:"server_updates,omitempty"`
	publishedUpdates       update.Policy  `json:"-"`
	publishedServerUpdates update.Policy  `json:"-"`
}

// loadConfig reads the server JSON, or returns the defaults when the path is empty.
func loadConfig(path string) Config {
	cfg := Config{
		Listen:                 ":8080",
		DB:                     "f2f.db",
		OllamaModel:            "ministral-3:3b",
		IndexTTLHours:          defaultIndexTTLHours,
		MaxClients:             defaultMaxClients,
		MaxIndexKiB:            defaultMaxIndexKiB,
		MaxWallRecordKiB:       defaultMaxWallRecordKiB,
		MaxWallChainKiB:        defaultMaxWallChainKiB,
		MaxWallRecords:         defaultMaxWallRecords,
		MetricsIntervalMinutes: defaultMetricsIntervalMinutes,
		ModPrompt:              "Refuse only explicit sex, violence, threats, and hate. Everything else is allowed, including announcements and jokes.",
		AllowPrivate:           false, // RFC1918 ranges are blocked unless explicitly enabled
		CommunityItems:         true,  // polls and the idea box are enabled unless the admin disables them
		SilenceMinutes:         30,    // kick and silence share this duration unless the admin changes it
		AutoBluetackL1:         false, // off by default (air-gap friendly)
		Terms:                  defaultTerms,
		FilterWords:            true, // omitted key stays on; "filter_words": false is the off switch
		AllowHooks:             true, // omitted key stays on; "allow_hooks": false disables forge webhooks
		AllowTranscribe:        true, // omitted key stays on; transcription still needs a speech model
		AllowFiles:             true, // omitted key stays on; "allow_files": false disables file search and sharing
		VoiceRoomMetadata:      protocol.VoiceMetadataHybrid,
	}
	if path == "" {
		cfg.OllamaTranscribeModel = normalizeTranscribeModel(cfg.OllamaTranscribeModel)
		normalizeOllamaNumCtx(&cfg)
		normalizeSizeLimits(&cfg)
		return cfg
	}
	b, err := os.ReadFile(path)
	if err != nil {
		log.Printf("config %s: %v (using defaults)", path, err)
		cfg.OllamaTranscribeModel = normalizeTranscribeModel(cfg.OllamaTranscribeModel)
		normalizeOllamaNumCtx(&cfg)
		normalizeSizeLimits(&cfg)
		return cfg
	}
	defaults := cfg
	if err := json.Unmarshal(b, &cfg); err != nil {
		log.Printf("config parse: %v (using defaults)", err)
		// Unmarshal can apply fields before returning a type error. Return the
		// original defaults rather than a partially parsed configuration.
		defaults.OllamaTranscribeModel = normalizeTranscribeModel(defaults.OllamaTranscribeModel)
		normalizeOllamaNumCtx(&defaults)
		normalizeSizeLimits(&defaults)
		return defaults
	}
	if cfg.VoiceRoomMetadata == "" {
		cfg.VoiceRoomMetadata = protocol.VoiceMetadataHybrid
	}
	if !protocol.ValidVoiceMetadataMode(cfg.VoiceRoomMetadata) {
		log.Printf("invalid voice_room_metadata %q; using client-only roster metadata", cfg.VoiceRoomMetadata)
		cfg.VoiceRoomMetadata = protocol.VoiceMetadataClient
	}
	expandConfigPaths(&cfg)
	cfg.OllamaTranscribeModel = normalizeTranscribeModel(cfg.OllamaTranscribeModel)
	normalizeOllamaNumCtx(&cfg)
	cfg.MetricsIntervalMinutes = normalizeMetricsIntervalMinutes(cfg.MetricsIntervalMinutes)
	normalizeSizeLimits(&cfg)
	log.Printf("loaded config from %s", path)
	return cfg
}

// applyRuntimeOverrides overlays the environment on a loaded configuration.
// An absent variable leaves the JSON value. An unusable boolean or duration
// is refused so the process does not start with a silent fallback.
func applyRuntimeOverrides(cfg *Config) error {
	if v := os.Getenv("OLLAMA_URL"); v != "" {
		cfg.OllamaURL = v
	}
	if v := os.Getenv("OLLAMA_MODEL"); v != "" {
		cfg.OllamaModel = v
	}
	if v := os.Getenv("OLLAMA_EXPERT_MODEL"); v != "" {
		cfg.OllamaExpertModel = v
	}
	if v, ok := os.LookupEnv("OLLAMA_TRANSCRIBE_MODEL"); ok {
		cfg.OllamaTranscribeModel = normalizeTranscribeModel(v)
	}
	applyOllamaNumCtxEnv(cfg)
	if v := os.Getenv("F2F_MOD"); v != "" {
		cfg.ModLevel = v
	}
	if v := os.Getenv("F2F_BLOCKLIST"); v != "" {
		cfg.Blocklist = v
	}
	if v, ok := os.LookupEnv("F2F_IP_WHITELIST"); ok {
		cfg.IPWhitelist = nil
		if strings.TrimSpace(v) != "" && !strings.EqualFold(strings.TrimSpace(v), "none") {
			for _, cidr := range strings.Split(v, ",") {
				cfg.IPWhitelist = append(cfg.IPWhitelist, strings.TrimSpace(cidr))
			}
		}
	}
	if v := os.Getenv("F2F_DB"); v != "" {
		cfg.DB = v
	}
	if v := os.Getenv("F2F_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if v := os.Getenv("F2F_PROXY_TOKEN"); v != "" {
		cfg.ProxyToken = strings.TrimSpace(v)
	}
	if v := os.Getenv("F2F_MOD_PROMPT"); v != "" {
		cfg.ModPrompt = v
	}
	if v := os.Getenv("F2F_AUTO_BLUETACK"); v == "1" || v == "true" {
		cfg.AutoBluetackL1 = true
	}
	if v, ok := os.LookupEnv("F2F_ALLOW_LOOPBACK"); ok {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid F2F_ALLOW_LOOPBACK %q: %w", v, err)
		}
		// Loopback is opt-in; an explicit false also overrides a JSON true.
		cfg.AllowLoopback = enabled
	}
	if err := applyCommunityItemsEnv(cfg); err != nil {
		return err
	}
	if err := applySilenceEnv(cfg); err != nil {
		return err
	}
	if cfg.SilenceMinutes <= 0 {
		cfg.SilenceMinutes = 30
	}
	if v := os.Getenv("F2F_MAX_CLIENTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.MaxClients = n
		}
	}
	if v := os.Getenv("F2F_INDEX_TTL_HOURS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.IndexTTLHours = n
		}
	}
	if v := os.Getenv("F2F_METRICS_INTERVAL_MINUTES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			log.Printf("metrics interval %q ignored: use a positive multiple of 8", v)
			cfg.MetricsIntervalMinutes = defaultMetricsIntervalMinutes
		} else {
			cfg.MetricsIntervalMinutes = normalizeMetricsIntervalMinutes(n)
		}
	} else {
		cfg.MetricsIntervalMinutes = normalizeMetricsIntervalMinutes(cfg.MetricsIntervalMinutes)
	}
	return nil
}

// loadEffectiveConfig returns the values a process started with this file
// would use, without opening the database or rewriting the JSON.
// A missing or unreadable file is refused, so the table cannot silently
// describe the built-in defaults.
func loadEffectiveConfig(path string) (Config, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Config{}, err
	}
	if info.Size() <= 0 || info.Size() > maxConfigFileBytes {
		return Config{}, fmt.Errorf("fichier de configuration trop grand ou vide")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(body, &probe); err != nil {
		return Config{}, fmt.Errorf("configuration illisible")
	}
	cfg := loadConfig(path)
	if err := applyRuntimeOverrides(&cfg); err != nil {
		return Config{}, err
	}
	expandConfigPaths(&cfg)
	cfg.ProxyToken = strings.TrimSpace(cfg.ProxyToken)
	if cfg.ProxyToken != "" && !listenIsLocalOnly(cfg.Listen) {
		return Config{}, fmt.Errorf("proxy token requires a unix socket or a loopback listen address, got %s", cfg.Listen)
	}
	if len(cfg.IPWhitelist) > 0 {
		if _, err := blocklist.ParseCIDRs(cfg.IPWhitelist); err != nil {
			return Config{}, fmt.Errorf("invalid ip_whitelist configuration: %w", err)
		}
	}
	if cfg.IndexTTLHours <= 0 {
		cfg.IndexTTLHours = defaultIndexTTLHours
	}
	if cfg.MaxClients <= 0 {
		cfg.MaxClients = defaultMaxClients
	}
	if strings.TrimSpace(cfg.ModLevel) == "" {
		cfg.ModLevel = "off"
	}
	terms, _, tooLong := prepareTerms(cfg.Terms)
	if tooLong {
		cfg.Terms = ""
	} else {
		cfg.Terms = terms
	}
	cfg.publishedUpdates = prepareClientUpdates(&cfg)
	cfg.publishedServerUpdates = prepareServerUpdates(&cfg)
	return cfg, nil
}

// sizeOrDefault keeps a startup log readable when a test builds a Config
// without going through loadConfig.
func sizeOrDefault(value, def int) int {
	if value <= 0 {
		return def
	}
	return value
}

// defaultMetricsIntervalMinutes is the sample period when the key is omitted.
const defaultMetricsIntervalMinutes = 16

// normalizeTranscribeModel keeps a short model tag. An empty value disables
// transcription. A tag with spaces or control characters is refused.
func normalizeTranscribeModel(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}
	if len(model) > 128 || strings.ContainsAny(model, " \t\r\n") {
		log.Printf("ollama_transcribe_model %q ignored", model)
		return ""
	}
	for _, r := range model {
		if r < 32 || r == 127 {
			log.Printf("ollama_transcribe_model ignored: control character")
			return ""
		}
	}
	return model
}

// normalizeOllamaNumCtx keeps each configured window inside the accepted range.
// Zero, the omitted value, leaves that model's window to the endpoint.
// 1024000 is accepted: it is an administrator choice, not a rounded default.
func normalizeOllamaNumCtx(cfg *Config) {
	cfg.OllamaNumCtx = normalizeNumCtx("ollama_num_ctx", cfg.OllamaNumCtx)
	cfg.OllamaExpertNumCtx = normalizeNumCtx("ollama_expert_num_ctx", cfg.OllamaExpertNumCtx)
	cfg.OllamaDecisionNumCtx = normalizeNumCtx("ollama_decision_num_ctx", cfg.OllamaDecisionNumCtx)
	cfg.OllamaTranscribeNumCtx = normalizeNumCtx("ollama_transcribe_num_ctx", cfg.OllamaTranscribeNumCtx)
}

// normalizeNumCtx returns a usable context window, or 0 when the endpoint should choose.
func normalizeNumCtx(name string, n int) int {
	if n == 0 {
		return 0
	}
	if n < bot.MinNumCtx || n > bot.MaxNumCtx {
		log.Printf("%s %d ignored: use 0 or %d to %d", name, n, bot.MinNumCtx, bot.MaxNumCtx)
		return 0
	}
	return n
}

// normalizeMetricsIntervalMinutes keeps a positive multiple of 8.
// Any other value, including 0, falls back to the default. An unusable
// non-zero value is logged; an omitted or zero value is silent.
func normalizeMetricsIntervalMinutes(minutes int) int {
	if minutes > 0 && minutes%8 == 0 {
		return minutes
	}
	if minutes != 0 && minutes != defaultMetricsIntervalMinutes {
		log.Printf("metrics interval %d min ignored: use a positive multiple of 8", minutes)
	}
	return defaultMetricsIntervalMinutes
}

// applyCommunityItemsEnv applies the optional F2F_COMMUNITY_ITEMS override.
// It accepts the boolean forms supported by strconv.ParseBool and leaves the
// JSON/default value untouched when the variable is absent.
func applyCommunityItemsEnv(cfg *Config) error {
	value, ok := os.LookupEnv("F2F_COMMUNITY_ITEMS")
	if !ok {
		return nil
	}
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return fmt.Errorf("invalid F2F_COMMUNITY_ITEMS %q: %w", value, err)
	}
	cfg.CommunityItems = enabled
	return nil
}

// applySilenceEnv applies the optional F2F_SILENCE_MINUTES override. The
// duration must be positive; kick and silence both use this single setting.
func applySilenceEnv(cfg *Config) error {
	value, ok := os.LookupEnv("F2F_SILENCE_MINUTES")
	if !ok {
		return nil
	}
	minutes, err := strconv.Atoi(value)
	if err != nil || minutes <= 0 {
		return fmt.Errorf("invalid F2F_SILENCE_MINUTES %q: expected a positive number of minutes", value)
	}
	cfg.SilenceMinutes = minutes
	return nil
}

// configBanner is the rule that opens and closes the startup configuration block.
// The two lines have the same width so the block stays visible among the other logs.
const configBanner = "================ configuration ================"

// logStartupConfig prints the settings that change how this process behaves,
// between two rules so the block is not mixed with the other startup lines.
// The compatible Ollama endpoint, including whether it answers, is part of that block.
// The moderation prompt and the terms text are left out. Each extra blocklist URL is already logged when it loads.
// termsTooLong is true when the configured text exceeded the cap and was dropped.
// It returns true when the configured model is ready.
func logStartupConfig(cfg Config, mod string, maxClients int, c *bot.Connector, termsTooLong bool) bool {
	if mod == "" {
		mod = "off"
	}
	create := "disabled"
	if cfg.AllowCreate {
		create = "allowed"
	}
	review := "off"
	if cfg.ReviewReported {
		review = "on"
	}
	private := "blocked"
	if cfg.AllowPrivate {
		private = "allowed"
	}
	loopback := "blocked"
	if cfg.AllowLoopback {
		loopback = "allowed for local tests"
	}
	indexes := "in memory, up to half the available RAM"
	if cfg.PersistIndexes {
		indexes = "on disk"
	}
	block := strings.TrimSpace(cfg.Blocklist)
	if block == "" {
		block = "none"
	}
	level1 := "off"
	if cfg.AutoBluetackL1 {
		level1 = "on"
	}
	// off evaluates nothing. Any other level asks the compatible Ollama endpoint
	// when one is configured, and otherwise matches a short keyword list.
	moderation := "text moderation " + mod
	if mod != "off" {
		via := "keywords"
		if c != nil && c.Enabled() {
			via = "endpoint compatible Ollama"
		}
		moderation += " via " + via
	}
	log.Println(configBanner)
	log.Printf("[config] listen %s", cfg.Listen)
	forwarded := "off"
	if strings.TrimSpace(cfg.ProxyToken) != "" {
		forwarded = "on for the local reverse proxy"
	}
	log.Printf("[config] forwarded client IP %s", forwarded)
	log.Printf("[config] peer events 16s")
	log.Printf("[config] database %s", cfg.DB)
	log.Printf("[config] metrics %s.metrics", cfg.DB)
	log.Printf("[config] metrics interval %d min", cfg.MetricsIntervalMinutes)
	log.Printf("[config] %s", moderation)
	log.Printf("[config] community creation %s", create)
	communityItems := "enabled"
	if !cfg.CommunityItems {
		communityItems = "disabled"
	}
	log.Printf("[config] community items %s", communityItems)
	log.Printf("[config] silence duration %d min", cfg.SilenceMinutes)
	log.Printf("[config] reported-wall review %s", review)
	words := "off"
	if cfg.FilterWords {
		words = "on"
	}
	log.Printf("[config] word filter %s", words)
	log.Printf("[config] private ranges %s", private)
	log.Printf("[config] loopback %s", loopback)
	hooks := "enabled"
	if !cfg.AllowHooks {
		hooks = "disabled"
	}
	log.Printf("[config] forge hooks %s", hooks)
	transcribeSwitch := "enabled"
	if !cfg.AllowTranscribe {
		transcribeSwitch = "disabled"
	}
	log.Printf("[config] transcription switch %s", transcribeSwitch)
	files := "enabled"
	if !cfg.AllowFiles {
		files = "disabled"
	}
	log.Printf("[config] file sharing %s", files)
	clientPorts, _ := protocol.ParsePortRanges(cfg.ClientPorts)
	log.Printf("[config] client ports %s", protocol.FormatPortRanges(clientPorts))
	log.Printf("[config] file indexes %s, %d per community", indexes, maxClients)
	records := sizeOrDefault(cfg.MaxWallRecords, defaultMaxWallRecords)
	log.Printf("[config] size limits index %d KiB, wall record %d KiB, wall chain %d KiB, wall records %d, wall read burst %d, wall reload log %d", sizeOrDefault(cfg.MaxIndexKiB, defaultMaxIndexKiB), sizeOrDefault(cfg.MaxWallRecordKiB, defaultMaxWallRecordKiB), sizeOrDefault(cfg.MaxWallChainKiB, defaultMaxWallChainKiB), records, wallReadBurst(records), wallFetchLimit(records))
	log.Printf("[config] server index expiry %d hours", cfg.IndexTTLHours)
	log.Printf("[config] local blocklist %s", block)
	log.Printf("[config] extra blocklists %d", len(cfg.Blocklists))
	whitelist := "off"
	if len(cfg.IPWhitelist) > 0 {
		whitelist = fmt.Sprintf("on (%d ranges)", len(cfg.IPWhitelist))
	}
	log.Printf("[config] IP whitelist %s", whitelist)
	log.Printf("[config] bluetack level1 %s", level1)
	terms := "none"
	if termsTooLong {
		terms = "too long, ignored"
	} else if cfg.Terms != "" {
		terms = "set"
	}
	log.Printf("[config] terms %s", terms)
	updates := cfg.publishedUpdates
	if updates.Source == "" {
		updates = prepareClientUpdates(&cfg)
	}
	log.Printf("[config] %s", formatClientUpdates(updates))
	serverUpdates := cfg.publishedServerUpdates
	if serverUpdates.Source == "" {
		serverUpdates = prepareServerUpdates(&cfg)
	}
	log.Printf("[config] %s", formatServerUpdates(serverUpdates))
	up := logOllamaStartup(c)
	expertModel := strings.TrimSpace(cfg.OllamaExpertModel)
	defaultModel := strings.TrimSpace(cfg.OllamaModel)
	if defaultModel == "" {
		defaultModel = "ministral-3:3b"
	}
	switch {
	case expertModel == "" || expertModel == defaultModel:
		log.Printf("[config] ollama expert model disabled")
	case c == nil || !c.Enabled():
		log.Printf("[config] ollama expert model configured but ollama is disabled (%s)", expertModel)
	default:
		log.Printf("[config] ollama expert model configured (%s)", expertModel)
	}
	transcribeModel := strings.TrimSpace(cfg.OllamaTranscribeModel)
	switch {
	case !cfg.AllowTranscribe:
		log.Printf("[config] voice transcription disabled")
	case transcribeModel == "":
		log.Printf("[config] voice transcription disabled")
	case c == nil || !c.Enabled():
		log.Printf("[config] voice transcription configured but ollama is disabled (%s)", transcribeModel)
	default:
		log.Printf("[config] voice transcription model %s", transcribeModel)
	}
	decisionModel := strings.TrimSpace(cfg.OllamaDecisionModel)
	switch {
	case decisionModel == "":
		log.Printf("[config] ollama decision model disabled")
	case c == nil || !c.Enabled():
		log.Printf("[config] ollama decision model configured but ollama is disabled (%s)", decisionModel)
	default:
		log.Printf("[config] ollama decision model configured (%s); evaluations still use the standard model", decisionModel)
	}
	log.Printf("[config] ollama context standard %s, expert %s, decision %s, audio %s", formatNumCtx(cfg.OllamaNumCtx), formatNumCtx(cfg.OllamaExpertNumCtx), formatNumCtx(cfg.OllamaDecisionNumCtx), formatNumCtx(cfg.OllamaTranscribeNumCtx))
	log.Println(strings.Repeat("=", len(configBanner)))
	return up
}

// formatNumCtx describes one configured window for the startup block.
func formatNumCtx(n int) string {
	if n <= 0 {
		return "endpoint"
	}
	return fmt.Sprintf("%d", n)
}
