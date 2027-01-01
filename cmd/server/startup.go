//go:build linux

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"f2f/internal/blocklist"
	"f2f/internal/bot"
	"f2f/internal/protocol"
	"f2f/internal/storage"
	"f2f/internal/version"
)

// proxyHangupIgnored reports a hangup that a local reverse proxy must not
// treat as a stop. A server without a proxy token still exits on SIGHUP.
func proxyHangupIgnored(proxyFront bool, sig os.Signal) bool {
	return proxyFront && sig == syscall.SIGHUP
}

// monitorLoop periodically records metrics. When an LLM connector is enabled,
// the same tick also asks it whether recent auth failures look like an attack.
// Recording itself does not depend on that connector. The first sample is
// written immediately so the resource log is not empty until the first interval.
func (s *Server) monitorLoop() {
	interval := s.metricsInterval
	if interval <= 0 {
		interval = time.Duration(defaultMetricsIntervalMinutes) * time.Minute
	}
	s.monitorTick()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		s.monitorTick()
	}
}

// monitorTick stores one metrics sample and, when needed, updates the auth alert.
// A missing LLM connector still records the sample. The connector is asked only
// when it is configured, and only after a failure is already counted.
func (s *Server) monitorTick() {
	// One reachability check per tick, not one per /status, so members cannot hammer Ollama.
	// When startup already found Ollama up, watchOllama does this check more often.
	if s.ollama != nil && s.ollama.Enabled() && !s.ollamaWatched.Load() {
		s.ollama.Healthy()
	}
	s.mu.RLock()
	var summary []string
	total := 0
	communities := len(s.communities)
	peers := 0
	for _, c := range s.communities {
		c.mu.RLock()
		peers += len(c.peers)
		c.mu.RUnlock()
	}
	for key, lo := range s.lockouts {
		if lo.failures > 0 {
			summary = append(summary, fmt.Sprintf("%s: %d failures (level %d)", key, lo.failures, lo.level))
			total += lo.failures
		}
	}
	s.mu.RUnlock()

	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	usage := s.sampleProcessUsage()
	s.metrics.Record(storage.Sample{
		Communities:  communities,
		Peers:        peers,
		AuthFailures: total,
		Goroutines:   runtime.NumGoroutine(),
		AllocMB:      int(m.Alloc / 1024 / 1024),
		GoRSSKB:      usage.GoRSSKB,
		GoCPUPct:     usage.GoCPUPct,
	})
	log.Print(usage.logLine())

	if s.store == nil {
		return
	}
	if total == 0 {
		s.store.SetSetting("last_alert", "")
		return
	}

	log.Printf("client auth anomalies: %d total failures", total)

	if s.ollama == nil || !s.ollama.Enabled() {
		if total > 50 {
			s.store.SetSetting("last_alert", fmt.Sprintf("High auth failure rate: %d", total))
		}
		return
	}

	// fetch history for context
	recent, _ := s.metrics.Recent(12) // last hour
	anomalies, _ := s.metrics.Anomalies(24, 5)
	var hist []string
	for _, r := range recent {
		hist = append(hist, fmt.Sprintf("ts=%v fails=%v peers=%v", r["ts"], r["auth_failures"], r["peers"]))
	}
	var anom []string
	for _, a := range anomalies {
		anom = append(anom, fmt.Sprintf("ts=%v fails=%v", a["ts"], a["auth_failures"]))
	}

	prompt := fmt.Sprintf(`Tu es un analyste sécurité pour un serveur f2f.
État actuel : communautés=%d pairs=%d échecs=%d goroutines=%d
Échecs en cours :
%s

Historique récent (échantillons) :
%s

Anomalies des dernières 24h :
%s

En t'appuyant sur l'évolution historique, y a-t-il une tendance anormale ou une attaque ?
Réponds uniquement par : OK, SUSPECT ou ATTAQUE
Puis une phrase courte.`, communities, peers, total, runtime.NumGoroutine(),
		strings.Join(summary, "\n"), strings.Join(hist, "\n"), strings.Join(anom, "\n"))

	if reply, err := s.ollama.Generate(prompt); err == nil {
		upper := strings.ToUpper(reply)
		if strings.Contains(upper, "ATTAQUE") || strings.Contains(upper, "SUSPECT") {
			log.Printf("BOT ALERT: %s", reply)
			s.store.SetSetting("last_alert", reply)
		} else {
			s.store.SetSetting("last_alert", "")
		}
	}
}

// reloadBlocklists rebuilds the active blocklist from embedded bogons,
// local files, and optional remote lists.
func (s *Server) reloadBlocklists(localFile string, extra []string, autoLevel1 bool, allowPrivate bool, allowLoopback bool) {
	var lists []*blocklist.List
	fails := 0

	// Include embedded bogons, with only the explicitly configured loopback
	// exception; private ranges remain controlled by allowPrivate.
	lists = append(lists, blocklist.EmbeddedBogonsWithLoopback(allowPrivate, allowLoopback))

	if localFile != "" {
		if l, err := blocklist.LoadFile(localFile); err == nil {
			lists = append(lists, l)
			log.Printf("loaded local blocklist %s", localFile)
		} else {
			fails++
			log.Printf("local blocklist %s: %v", localFile, err)
		}
	}

	if autoLevel1 {
		log.Println("trying Bluetack Level1 (optional)...")
		if l, err := blocklist.Download(blocklist.BluetackLevel1); err == nil {
			lists = append(lists, l)
			log.Println("Bluetack Level1 loaded")
		} else {
			fails++
			log.Printf("Bluetack Level1 skipped: %v", err)
		}
	}

	for _, u := range extra {
		if l, err := blocklist.Download(u); err == nil {
			lists = append(lists, l)
			log.Printf("loaded extra blocklist %s", u)
		} else {
			fails++
			log.Printf("extra blocklist %s: %v", u, err)
		}
	}

	s.mu.Lock()
	s.bl = blocklist.Merge(lists...)
	s.blockFails = fails
	s.mu.Unlock()
}

// main starts the server from the configuration file and the environment.
func main() {
	configPath := flag.String("config", os.Getenv("F2F_CONFIG"), "path to JSON config file")
	debug := flag.Bool("debug", false, "log HTTP method, route, status, and duration")
	flag.Parse()
	if handled, err := runAdminCommand(flag.Args(), *configPath); handled {
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	debugLogging = *debug || os.Getenv("F2F_DEBUG") == "1" || strings.EqualFold(os.Getenv("F2F_DEBUG"), "true")

	syncConfigAtStartup(*configPath)
	cfg := loadConfig(*configPath)

	// Environment overrides (useful in systemd)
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
	applyOllamaNumCtxEnv(&cfg)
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
			log.Fatalf("invalid F2F_ALLOW_LOOPBACK %q: %v", v, err)
		}
		// Loopback is opt-in; an explicit false also overrides a JSON true.
		cfg.AllowLoopback = enabled
	}
	if err := applyCommunityItemsEnv(&cfg); err != nil {
		log.Fatalf("%v", err)
	}
	if err := applySilenceEnv(&cfg); err != nil {
		log.Fatalf("%v", err)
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
	expandConfigPaths(&cfg)
	cfg.ProxyToken = strings.TrimSpace(cfg.ProxyToken)
	if cfg.ProxyToken != "" && !listenIsLocalOnly(cfg.Listen) {
		log.Fatalf("proxy token requires a unix socket or a loopback listen address, got %s", cfg.Listen)
	}
	if dir := filepath.Dir(cfg.DB); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			log.Fatalf("database directory: %v", err)
		}
	}
	// The configuration block is printed only after SQLite opens. A failed
	// open would otherwise hide the path that error 14 refused.
	log.Printf("database %s", cfg.DB)

	var ipWhitelist *blocklist.List
	if len(cfg.IPWhitelist) > 0 {
		var err error
		ipWhitelist, err = blocklist.ParseCIDRs(cfg.IPWhitelist)
		if err != nil {
			log.Fatalf("invalid ip_whitelist configuration: %v", err)
		}
	}
	s := NewServer(cfg.OllamaURL, cfg.OllamaModel, cfg.OllamaExpertModel, cfg.DB, cfg.ModLevel, cfg.Blocklist, cfg.Blocklists, cfg.AutoBluetackL1, cfg.AllowCreate, cfg.AllowPrivate, cfg.PersistIndexes, cfg.AllowLoopback)
	s.communityItemsDisabled = !cfg.CommunityItems
	s.silenceDuration = time.Duration(cfg.SilenceMinutes) * time.Minute
	if cfg.IndexTTLHours <= 0 {
		cfg.IndexTTLHours = defaultIndexTTLHours
	}
	s.indexTTLHours = cfg.IndexTTLHours
	s.metricsInterval = time.Duration(cfg.MetricsIntervalMinutes) * time.Minute
	s.cleanupIndexes(s.indexTTLHours)
	s.ipWhitelist = ipWhitelist
	s.setDecisionModel(cfg.OllamaURL, cfg.OllamaDecisionModel)
	s.setTranscribeModel(cfg.OllamaURL, cfg.OllamaTranscribeModel)
	s.applyOllamaContexts(cfg)
	termsText, termsHash, termsTooLong := prepareTerms(cfg.Terms)
	cfg.Terms = termsText
	s.terms = termsText
	s.termsHash = termsHash
	s.reviewReported = cfg.ReviewReported
	s.filterWords = cfg.FilterWords
	s.themeModerators = themeModeratorSet(cfg.ThemeModerators)
	ranges, skipped := protocol.ParsePortRanges(cfg.ClientPorts)
	for _, entry := range skipped {
		log.Printf("client ports: ignored %q", entry)
	}
	s.clientPorts = ranges
	cfg.publishedUpdates = prepareClientUpdates(&cfg)
	s.clientUpdates = cfg.publishedUpdates
	cfg.publishedServerUpdates = prepareServerUpdates(&cfg)
	// A proxy token means this process is reached only through a local front.
	// Hangup from that front must not stop the server.
	s.proxyFront = cfg.ProxyToken != ""
	s.maxClients = cfg.MaxClients
	if s.maxClients <= 0 {
		s.maxClients = defaultMaxClients
	}
	s.voiceRoomMetadata = cfg.VoiceRoomMetadata
	if !protocol.ValidVoiceMetadataMode(s.voiceRoomMetadata) {
		s.voiceRoomMetadata = protocol.VoiceMetadataClient
	}
	s.applySizeLimits(cfg)
	logStartupConfig(cfg, s.modLevel, s.maxClients, s.ollama, termsTooLong)
	// Metrics run even when no LLM connector is configured. The same loop
	// asks the connector about auth failures only when that connector exists.
	go s.monitorLoop()
	if s.ollama.Enabled() {
		s.ollamaWatched.Store(true)
		go s.watchOllama(nil)
	}
	if s.ollamaExpert != nil && s.ollamaExpert.Enabled() {
		s.ollamaExpert.Healthy()
		go s.watchOllamaConnector(s.ollamaExpert, nil)
	}
	if s.ollamaDecision != nil && s.ollamaDecision.Enabled() {
		s.ollamaDecision.Healthy()
		go s.watchOllamaConnector(s.ollamaDecision, nil)
	}
	if s.ollamaTranscribe != nil && s.ollamaTranscribe.Enabled() {
		s.ollamaTranscribe.Healthy()
		go s.watchOllamaConnector(s.ollamaTranscribe, nil)
	}
	go s.preloadOllamaModels()
	s.reportIndexPressure(false)
	if cfg.ModPrompt != "" {
		s.store.SetSetting("mod_prompt", cfg.ModPrompt)
	}

	mux := http.NewServeMux()
	// Apply source-IP policy before routing any HTTP endpoint. The POST budget
	// sits behind that policy and before the mux, so unknown routes are covered.
	handler := s.limitPosts(mux)
	handler = guardRequests(s, cfg.ProxyToken, handler)
	if debugLogging {
		handler = debugHTTPHandler(handler)
	}

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ok")
	})
	mux.HandleFunc("/v1/presence", s.handlePresence)
	mux.HandleFunc("/v1/peers", s.handlePeers)
	mux.HandleFunc("/v1/peer-events", s.handlePeerEvents)
	mux.HandleFunc("/v1/signal", s.handleSignal)
	mux.HandleFunc("/v1/voice/signal", s.handleVoiceSignal)
	mux.HandleFunc("/v1/voice/room", s.handleVoiceRoom)
	mux.HandleFunc("/v1/voice/transcribe", s.handleVoiceTranscribe)
	mux.HandleFunc("/v1/bot", s.handleBot)
	mux.HandleFunc("/v1/mod", s.handleMod)
	mux.HandleFunc("/v1/role", s.handleRole)
	mux.HandleFunc("/v1/moderate-text", s.handleModerateText)
	mux.HandleFunc("/v1/community/mod", s.handleSetCommunityMod)
	mux.HandleFunc("/v1/community/wall-post", s.handleWallPost)
	mux.HandleFunc("/v1/community/word-filter", s.handleWordFilter)
	mux.HandleFunc("/v1/blocklist/update", s.handleBlocklistUpdate)
	mux.HandleFunc("/v1/relay", s.handleRelay)
	mux.HandleFunc("/v1/index", s.handleIndex)
	mux.HandleFunc("/v1/wall", s.handleWall)
	mux.HandleFunc("/v1/wall/bot-report", s.handleBotReport)
	mux.HandleFunc("/v1/community/hook", s.handleCommunityHook)
	mux.HandleFunc("/v1/hook/", s.handleHookIngest)
	mux.HandleFunc("/v1/community/challenge", s.handleCommunityChallenge)
	mux.HandleFunc("/v1/community/create", s.handleCreateCommunity)
	mux.HandleFunc("/v1/community/migrate", s.handleMigrateCommunity)
	mux.HandleFunc("/v1/community/rotate", s.handleRotateCommunity)
	mux.HandleFunc("/v1/community/rekey", s.handleCommunityRekey)
	mux.HandleFunc("/v1/community/wall-rekey", s.handleWallRekey)
	mux.HandleFunc("/v1/community/item-rekey", s.handleItemRekey)
	mux.HandleFunc("/v1/community/leave", s.handleLeave)
	mux.HandleFunc("/v1/community/transfer", s.handleTransfer)
	if !s.communityItemsDisabled {
		mux.HandleFunc("/v1/community/poll", func(w http.ResponseWriter, r *http.Request) {
			s.handleCreateCommunityItem(w, r, protocol.CommunityItemPoll)
		})
		mux.HandleFunc("/v1/community/idea", func(w http.ResponseWriter, r *http.Request) {
			s.handleCreateCommunityItem(w, r, protocol.CommunityItemIdea)
		})
		mux.HandleFunc("/v1/community/polls", func(w http.ResponseWriter, r *http.Request) {
			s.handleListCommunityItems(w, r, protocol.CommunityItemPoll, false)
		})
		mux.HandleFunc("/v1/community/ideas", func(w http.ResponseWriter, r *http.Request) {
			s.handleListCommunityItems(w, r, protocol.CommunityItemIdea, false)
		})
		mux.HandleFunc("/v1/community/polls/count", func(w http.ResponseWriter, r *http.Request) {
			s.handleCountCommunityItems(w, r, protocol.CommunityItemPoll)
		})
		mux.HandleFunc("/v1/community/ideas/count", func(w http.ResponseWriter, r *http.Request) {
			s.handleCountCommunityItems(w, r, protocol.CommunityItemIdea)
		})
		mux.HandleFunc("/v1/community/polls/archives", func(w http.ResponseWriter, r *http.Request) {
			s.handleListCommunityItems(w, r, protocol.CommunityItemPoll, true)
		})
		mux.HandleFunc("/v1/community/ideas/archives", func(w http.ResponseWriter, r *http.Request) {
			s.handleListCommunityItems(w, r, protocol.CommunityItemIdea, true)
		})
		mux.HandleFunc("/v1/community/poll/action", func(w http.ResponseWriter, r *http.Request) {
			s.handleCommunityItemAction(w, r, protocol.CommunityItemPoll)
		})
		mux.HandleFunc("/v1/community/idea/action", func(w http.ResponseWriter, r *http.Request) {
			s.handleCommunityItemAction(w, r, protocol.CommunityItemIdea)
		})
		mux.HandleFunc("/v1/community/poll/vote", func(w http.ResponseWriter, r *http.Request) {
			s.handleCommunityItemResponse(w, r, protocol.CommunityItemPoll, protocol.CommunityItemVote)
		})
		mux.HandleFunc("/v1/community/idea/react", func(w http.ResponseWriter, r *http.Request) {
			s.handleCommunityItemResponse(w, r, protocol.CommunityItemIdea, protocol.CommunityItemReaction)
		})
		mux.HandleFunc("/v1/community/polls/votes", func(w http.ResponseWriter, r *http.Request) {
			s.handleListCommunityItemResponses(w, r, protocol.CommunityItemPoll, protocol.CommunityItemVote, false)
		})
		mux.HandleFunc("/v1/community/polls/votes/archives", func(w http.ResponseWriter, r *http.Request) {
			s.handleListCommunityItemResponses(w, r, protocol.CommunityItemPoll, protocol.CommunityItemVote, true)
		})
		mux.HandleFunc("/v1/community/ideas/reactions", func(w http.ResponseWriter, r *http.Request) {
			s.handleListCommunityItemResponses(w, r, protocol.CommunityItemIdea, protocol.CommunityItemReaction, false)
		})
		mux.HandleFunc("/v1/community/ideas/reactions/archives", func(w http.ResponseWriter, r *http.Request) {
			s.handleListCommunityItemResponses(w, r, protocol.CommunityItemIdea, protocol.CommunityItemReaction, true)
		})
		mux.HandleFunc("/v1/community/poll/report", func(w http.ResponseWriter, r *http.Request) {
			s.handleCommunityItemReport(w, r, protocol.CommunityItemPoll)
		})
		mux.HandleFunc("/v1/community/idea/report", func(w http.ResponseWriter, r *http.Request) {
			s.handleCommunityItemReport(w, r, protocol.CommunityItemIdea)
		})
		mux.HandleFunc("/v1/community/polls/reports", func(w http.ResponseWriter, r *http.Request) {
			s.handleListCommunityItemReports(w, r, protocol.CommunityItemPoll)
		})
		mux.HandleFunc("/v1/community/ideas/reports", func(w http.ResponseWriter, r *http.Request) {
			s.handleListCommunityItemReports(w, r, protocol.CommunityItemIdea)
		})
		mux.HandleFunc("/v1/community/poll/report/ignore", func(w http.ResponseWriter, r *http.Request) {
			s.handleCommunityItemIgnore(w, r, protocol.CommunityItemPoll)
		})
		mux.HandleFunc("/v1/community/idea/report/ignore", func(w http.ResponseWriter, r *http.Request) {
			s.handleCommunityItemIgnore(w, r, protocol.CommunityItemIdea)
		})
	}
	mux.HandleFunc("/v1/image/check", s.handleImageCheck)
	mux.HandleFunc("/v1/alert", s.handleAlert)
	mux.HandleFunc("/v1/metrics", s.handleMetrics)
	mux.HandleFunc("/v1/info", s.handleServerInfo)
	mux.HandleFunc("/v1/terms", s.handleTerms)
	mux.HandleFunc("/v1/templates", s.handleTemplates)
	mux.HandleFunc("/v1/templates/drop", s.handleTemplateDrop)
	mux.HandleFunc("/v1/templates/report", s.handleTemplateReport)
	mux.HandleFunc("/v1/templates/reports", s.handleTemplateReports)
	mux.HandleFunc("/v1/templates/ignore", s.handleTemplateIgnore)
	mux.HandleFunc("/v1/templates/remove", s.handleTemplateRemove)
	mux.HandleFunc("/v1/template/preview", s.handleTemplatePreview)
	mux.HandleFunc("/v1/template", s.handleTemplateGet)

	ln, err := listenAddr(cfg.Listen)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.Listen, err)
	}
	controlPath := *configPath
	if strings.TrimSpace(controlPath) == "" {
		controlPath = cfg.DB
	}
	controlPath, err = filepath.Abs(controlPath)
	if err != nil {
		log.Fatal(err)
	}
	// ReadTimeout covers a slow upload. WriteTimeout covers an expert
	// generation (8 minutes) and a peer-events hold. The transcription route
	// lengthens its own deadlines for a large recording. IdleTimeout bounds a
	// kept-alive connection that is no longer sending.
	httpServer := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       128 * time.Second,
		WriteTimeout:      512 * time.Second,
		IdleTimeout:       128 * time.Second,
	}
	_, _, adminCleanup, adminErr := startAdminServer(s, controlPath, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	})
	if adminErr != nil {
		log.Printf("admin endpoint: %v", adminErr)
	} else {
		_ = os.Remove(reloadMarkerPath(controlPath))
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigCh)
	go func() {
		for sig := range sigCh {
			// Behind a local reverse proxy, hangup must not stop the server.
			// SIGTERM and the interrupt still shut it down.
			if proxyHangupIgnored(s.proxyFront, sig) {
				log.Printf("ignoring %v", sig)
				continue
			}
			log.Printf("shutdown: %v", sig)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = httpServer.Shutdown(ctx)
			cancel()
			return
		}
	}()

	log.Printf("f2f server on %s (mod=%s, db=%s)", cfg.Listen, s.modLevel, cfg.DB)
	log.Printf("f2f server pid=%d parent=%d version=%s", os.Getpid(), os.Getppid(), version.Current())
	serveErr := httpServer.Serve(ln)
	if adminCleanup != nil {
		adminCleanup()
	}
	closeServerStores(s)
	_ = os.Remove(adminInfoPath(controlPath))
	if serveErr != nil && serveErr != http.ErrServerClosed {
		log.Fatal(serveErr)
	}
	log.Print("f2f server stopped")
}

// ollamaWatchInterval is how often a connector that answered at startup is checked again.
// Tests shorten it. One server-side probe, not one per /status.
var ollamaWatchInterval = time.Minute

// logOllamaStartup says whether the connector has an address and whether it answers.
// The line belongs in the configuration block. A missing URL is not a failure.
// A configured URL is checked once. It returns true only when that check succeeded,
// which is when later changes are watched.
func logOllamaStartup(c *bot.Connector) bool {
	if c == nil || !c.Enabled() {
		log.Printf("[config] ollama not configured")
		return false
	}
	if c.Healthy() {
		log.Printf("[config] ollama ok (model %s)", c.Model)
		return true
	}
	log.Printf("[config] ollama not ready (model %s)", c.Model)
	return false
}

// watchOllama tracks an enabled connector from its current state, including startup failure.
// It logs when the endpoint stops answering and when it answers again.
// A closed stop channel ends the loop. A nil channel watches until the process exits.
// Healthy updates the failure flag /status already shows, without a line on every probe.
func (s *Server) watchOllama(stop <-chan struct{}) {
	s.watchOllamaConnector(s.ollama, stop)
}

// watchOllamaConnector polls one configured model and logs only readiness transitions.
func (s *Server) watchOllamaConnector(connector *bot.Connector, stop <-chan struct{}) {
	if connector == nil || !connector.Enabled() {
		return
	}
	up := connector.Up()
	ticker := time.NewTicker(ollamaWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			next := connector.Healthy()
			if next == up {
				continue
			}
			up = next
			if next {
				log.Printf("ollama: ready again (model %s)", connector.Model)
				continue
			}
			log.Printf("ollama: not ready (model %s)", connector.Model)
		}
	}
}

// sqlitePathNote explains SQLite error 14, which only says the file could
// not be opened. The path may be a directory, unreadable, or beside a
// sidecar that is itself a directory.
func sqlitePathNote(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	if info, err := os.Stat(abs); err == nil && info.IsDir() {
		return " (path is a directory)"
	}
	if info, err := os.Stat(abs); err == nil && info.Mode().Perm()&0o600 != 0o600 {
		return " (database file is not readable and writable)"
	}
	for _, side := range []string{abs + "-wal", abs + "-shm"} {
		if info, err := os.Stat(side); err == nil && info.IsDir() {
			return " (sidecar path is a directory)"
		}
	}
	parent := filepath.Dir(abs)
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		return " (parent directory is missing)"
	}
	return ""
}
