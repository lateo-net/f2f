//go:build linux

package main

import (
	"fmt"
	"strconv"
	"strings"

	"f2f/internal/blocklist"
	"f2f/internal/bot"
	"f2f/internal/protocol"
	"f2f/internal/update"
)

// exposureWarningText is the French moderator wording for one deployment code.
// The administrator table reuses these sentences so the CLI and the window stay aligned.
var exposureWarningText = map[string]string{
	exposureListenPublic:    "Le serveur écoute hors de la boucle locale. Sur un LAN fermé, c’est souvent le réglage attendu. Si ce réseau est joignable depuis Internet, le processus est exposé.",
	exposureNoProxy:         "Aucun proxy n’est configuré. Le transport vers le serveur peut être lu sur le chemin. Sur un LAN fermé, c’est un compromis connu.",
	exposurePortOpen:        "Le pare-feu ne bloque pas le port {port} du serveur.",
	exposureFirewallDenied:  "Le pare-feu n’a pas pu être vérifié : le processus n’a pas les privilèges nécessaires.",
	exposureFirewallUnknown: "Le pare-feu n’a pas pu être vérifié.",
	exposureAllowLoopback:   "allow_loopback est activé. Ce réglage est réservé à un test local.",
	exposureAllowPrivate:    "allow_private est activé. Sur un LAN en adresses privées, c’est souvent nécessaire. Sur un serveur joignable depuis Internet, ce réglage élargit les adresses acceptées.",
	exposureNoWhitelist:     "Aucune liste d’adresses n’est configurée. Toute adresse admise par les autres contrôles peut joindre le serveur.",
	exposureClientPortsAny:  "Aucun port pair-à-pair n’est imposé. Les clients peuvent annoncer n’importe quel port au-dessus de 1024.",
	exposureAllowCreate:     "La création de communautés est autorisée.",
	exposureTranscribeHTTP:  "La transcription est active sans proxy. Le WAV peut être lu sur le chemin.",
	exposureUpdateHTTP:      "Une politique de mise à jour accepte une source HTTP.",
	exposureOllamaRemote:    "L’endpoint d’inférence n’est pas sur cette machine.",
	exposureReviewReported:  "review_reported est activé. Le texte signalé du mur est transmis en clair au serveur pour relecture.",
}

// runConfigShow prints the effective configuration as an ASCII table.
func runConfigShow(configPath string) error {
	if strings.TrimSpace(configPath) == "" {
		return fmt.Errorf("config show demande -config")
	}
	cfg, err := loadEffectiveConfig(configPath)
	if err != nil {
		return err
	}
	fmt.Println(formatConfigShow(cfg))
	return nil
}

// runConfigSafety prints the moderator deployment warnings as an ASCII table.
func runConfigSafety(configPath string) error {
	if strings.TrimSpace(configPath) == "" {
		return fmt.Errorf("config safety demande -config")
	}
	cfg, err := loadEffectiveConfig(configPath)
	if err != nil {
		return err
	}
	fmt.Println(formatConfigSafety(cfg))
	return nil
}

// formatConfigShow lists the values the next start would use.
// The proxy token is reported only as present or absent.
func formatConfigShow(cfg Config) string {
	ports, _ := protocol.ParsePortRanges(cfg.ClientPorts)
	terms := "aucune"
	if cfg.Terms != "" {
		terms = cfg.Terms
	}
	token := "absent"
	if strings.TrimSpace(cfg.ProxyToken) != "" {
		token = "défini"
	}
	rows := [][]string{
		{"listen", cfg.Listen},
		{"db", cfg.DB},
		{"ollama_url", emptyConfigValue(cfg.OllamaURL)},
		{"ollama_model", emptyConfigValue(cfg.OllamaModel)},
		{"ollama_expert_model", emptyConfigValue(cfg.OllamaExpertModel)},
		{"ollama_decision_model", emptyConfigValue(cfg.OllamaDecisionModel)},
		{"ollama_transcribe_model", emptyConfigValue(cfg.OllamaTranscribeModel)},
		{"ollama_num_ctx", formatNumCtx(cfg.OllamaNumCtx)},
		{"ollama_expert_num_ctx", formatNumCtx(cfg.OllamaExpertNumCtx)},
		{"ollama_decision_num_ctx", formatNumCtx(cfg.OllamaDecisionNumCtx)},
		{"ollama_transcribe_num_ctx", formatNumCtx(cfg.OllamaTranscribeNumCtx)},
		{"mod_level", cfg.ModLevel},
		{"mod_prompt", emptyConfigValue(cfg.ModPrompt)},
		{"index_ttl_hours", strconv.Itoa(cfg.IndexTTLHours)},
		{"max_clients", strconv.Itoa(cfg.MaxClients)},
		{"max_index_kib", strconv.Itoa(cfg.MaxIndexKiB)},
		{"max_wall_record_kib", strconv.Itoa(cfg.MaxWallRecordKiB)},
		{"max_wall_chain_kib", strconv.Itoa(cfg.MaxWallChainKiB)},
		{"max_wall_records", strconv.Itoa(cfg.MaxWallRecords)},
		{"metrics_interval_minutes", strconv.Itoa(cfg.MetricsIntervalMinutes)},
		{"allow_create", strconv.FormatBool(cfg.AllowCreate)},
		{"community_items", strconv.FormatBool(cfg.CommunityItems)},
		{"silence_minutes", strconv.Itoa(cfg.SilenceMinutes)},
		{"review_reported", strconv.FormatBool(cfg.ReviewReported)},
		{"filter_words", strconv.FormatBool(cfg.FilterWords)},
		{"allow_private", strconv.FormatBool(cfg.AllowPrivate)},
		{"allow_loopback", strconv.FormatBool(cfg.AllowLoopback)},
		{"allow_hooks", strconv.FormatBool(cfg.AllowHooks)},
		{"allow_transcribe", strconv.FormatBool(cfg.AllowTranscribe)},
		{"allow_files", strconv.FormatBool(cfg.AllowFiles)},
		{"persist_indexes", strconv.FormatBool(cfg.PersistIndexes)},
		{"blocklist", emptyConfigValue(cfg.Blocklist)},
		{"blocklists", joinConfigList(cfg.Blocklists)},
		{"ip_whitelist", joinConfigList(cfg.IPWhitelist)},
		{"auto_bluetack_level1", strconv.FormatBool(cfg.AutoBluetackL1)},
		{"terms", terms},
		{"proxy_token", token},
		{"client_ports", protocol.FormatPortRanges(ports)},
		{"voice_room_metadata", cfg.VoiceRoomMetadata},
		{"theme_moderators", joinConfigList(cfg.ThemeModerators)},
	}
	rows = append(rows, updatePolicyRows("client_updates", cfg.publishedUpdates)...)
	rows = append(rows, updatePolicyRows("server_updates", cfg.publishedServerUpdates)...)
	return asciiTable([]string{"Paramètre", "Valeur"}, rows)
}

// formatConfigSafety lists the same deployment warnings the moderator window shows.
// An empty set still prints one row, so the command always returns a table.
func formatConfigSafety(cfg Config) string {
	s := exposureServerFromConfig(cfg)
	codes, port := s.computeExposure()
	rows := make([][]string, 0, len(codes))
	for _, item := range codes {
		text := exposureWarningText[item.Code]
		if text == "" {
			text = item.Code
		}
		named := item.Port
		if named <= 0 {
			named = port
		}
		if named <= 0 {
			named = 8080
		}
		text = strings.ReplaceAll(text, "{port}", strconv.Itoa(named))
		rows = append(rows, []string{exposureSeverityLabel(item.Severity), text})
	}
	if len(rows) == 0 {
		rows = append(rows, []string{"—", "Aucun avertissement de déploiement."})
	}
	return asciiTable([]string{"Gravité", "Avertissement"}, rows)
}

// exposureServerFromConfig builds the in-memory view used by the moderator warnings.
// It does not open the database or contact the model endpoint.
func exposureServerFromConfig(cfg Config) *Server {
	s := &Server{
		listenAddr:         cfg.Listen,
		proxyConfigured:    strings.TrimSpace(cfg.ProxyToken) != "",
		allowLoopback:      cfg.AllowLoopback,
		allowPrivate:       cfg.AllowPrivate,
		allowCreate:        cfg.AllowCreate,
		reviewReported:     cfg.ReviewReported,
		transcribeDisabled: !cfg.AllowTranscribe,
		clientUpdates:      cfg.publishedUpdates,
		serverAllowHTTP:    cfg.publishedServerUpdates.AllowHTTP,
		ollama:             bot.New(cfg.OllamaURL, cfg.OllamaModel),
	}
	if len(cfg.IPWhitelist) > 0 {
		if list, err := blocklist.ParseCIDRs(cfg.IPWhitelist); err == nil {
			s.ipWhitelist = list
		}
	}
	ranges, _ := protocol.ParsePortRanges(cfg.ClientPorts)
	s.clientPorts = ranges
	s.setTranscribeModel(cfg.OllamaURL, cfg.OllamaTranscribeModel)
	return s
}

// exposureSeverityLabel turns the stored severity into the moderator label.
func exposureSeverityLabel(severity string) string {
	switch severity {
	case exposureHigh:
		return "Élevé"
	case exposureLow:
		return "Faible"
	default:
		return "Modéré"
	}
}

// updatePolicyRows flattens one update policy into table rows.
func updatePolicyRows(prefix string, policy update.Policy) [][]string {
	channel := policy.Channel
	if channel == "" {
		channel = "libre"
	}
	rows := [][]string{
		{prefix + ".enabled", strconv.FormatBool(policy.Enabled)},
		{prefix + ".source", emptyConfigValue(policy.Source)},
		{prefix + ".channel", channel},
		{prefix + ".forge", emptyConfigValue(policy.Forge)},
		{prefix + ".url", emptyConfigValue(policy.URL)},
		{prefix + ".branch", emptyConfigValue(policy.Branch)},
		{prefix + ".allow_http", strconv.FormatBool(policy.AllowHTTP)},
	}
	if prefix == "client_updates" {
		rows = append(rows,
			[]string{prefix + ".auto_check", optionalBool(policy.AutoCheck)},
			[]string{prefix + ".auto_install", optionalBool(policy.AutoInstall)},
		)
	}
	return rows
}

// optionalBool prints a free client choice as libre.
func optionalBool(value *bool) string {
	if value == nil {
		return "libre"
	}
	return strconv.FormatBool(*value)
}

// emptyConfigValue keeps a blank cell from looking like a missing row.
func emptyConfigValue(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(vide)"
	}
	return value
}

// joinConfigList prints a configured list, or a dash when it is empty.
func joinConfigList(values []string) string {
	if len(values) == 0 {
		return "(vide)"
	}
	return strings.Join(values, ", ")
}
