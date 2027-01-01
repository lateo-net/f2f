//go:build linux

package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"f2f/internal/protocol"
	"f2f/internal/storage"
	"f2f/internal/version"
)

// processSample is one resource reading stored with the other metrics.
type processSample struct {
	GoPID     int
	GoRSSKB   int
	GoCPUPct  int
	GoThreads int
}

// sampleProcessUsage reads the Go server, then turns CPU ticks into a percent
// of one core since the previous sample.
func (s *Server) sampleProcessUsage() processSample {
	now := time.Now()
	self := readSelfUsage()
	out := processSample{
		GoPID:     self.PID,
		GoRSSKB:   -1,
		GoCPUPct:  -1,
		GoThreads: -1,
	}
	if self.OK {
		out.GoRSSKB = int(self.RSSKB)
		out.GoThreads = self.Threads
		out.GoCPUPct = cpuPercent(s.prevGoTicks, self.CPUTicks, s.prevUsageAt, now)
		s.prevGoTicks = self.CPUTicks
	}
	s.prevUsageAt = now
	return out
}

// cpuPercent converts a tick delta into a percent of one CPU core.
// The first sample, or a counter that moved backwards, stays unknown.
func cpuPercent(prevTicks, ticks int64, prevAt, now time.Time) int {
	if prevTicks < 0 || ticks < 0 || prevAt.IsZero() {
		return -1
	}
	elapsed := now.Sub(prevAt).Seconds()
	if elapsed <= 0 {
		return -1
	}
	delta := ticks - prevTicks
	if delta < 0 {
		return -1
	}
	return int(float64(delta)/float64(clockTicks())/elapsed*100 + 0.5)
}

// logLine is the host-facing resource line for the Go server.
func (p processSample) logLine() string {
	return fmt.Sprintf("resources: server pid=%d rss_kb=%s cpu_pct=%s threads=%s",
		p.GoPID, metricText(p.GoRSSKB), metricText(p.GoCPUPct), metricText(p.GoThreads))
}

// metricText prints a missing reading as a dash.
func metricText(n int) string {
	if n < 0 {
		return "-"
	}
	return strconv.Itoa(n)
}

// metricsWindows are the periods printed by the metrics command.
var metricsWindows = []struct {
	title string
	age   time.Duration
}{
	{"Dernière heure", time.Hour},
	{"Dernières 24 heures", 24 * time.Hour},
	{"Dernière semaine", 7 * 24 * time.Hour},
	{"Dernier mois", 30 * 24 * time.Hour},
}

// runMetricsCommand prints the metrics database as ASCII tables.
// It reads the file beside the configured database and does not start the server.
func runMetricsCommand(args []string, configPath string) error {
	if len(args) != 0 {
		return fmt.Errorf("metrics takes no arguments")
	}
	cfg := loadAdminConfig(configPath)
	path := cfg.DB + ".metrics"
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("metrics database %s: %w", path, err)
	}
	store, err := storage.OpenMetrics(path)
	if err != nil {
		return err
	}
	defer store.Close()
	text, err := formatMetricsReport(store, time.Now())
	if err != nil {
		return err
	}
	fmt.Print(text)
	return nil
}

// formatMetricsReport builds one summary table per window, plus the last-hour samples.
func formatMetricsReport(store *storage.MetricsStore, now time.Time) (string, error) {
	var b strings.Builder
	for i, window := range metricsWindows {
		samples, err := store.Since(now.Add(-window.age).Unix())
		if err != nil {
			return "", err
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(window.title)
		b.WriteByte('\n')
		b.WriteString(metricsSummaryTable(samples))
		b.WriteByte('\n')
		if window.age == time.Hour {
			b.WriteByte('\n')
			b.WriteString(metricsSampleTable(samples))
			b.WriteByte('\n')
		}
	}
	return b.String(), nil
}

// metricsSummaryTable aggregates one window. An empty window still prints a row.
func metricsSummaryTable(samples []storage.Sample) string {
	rows := [][]string{{
		strconv.Itoa(len(samples)),
		metricText(maxSample(samples, func(s storage.Sample) int { return s.Peers })),
		metricText(avgSample(samples, func(s storage.Sample) int { return s.GoRSSKB })),
		metricText(maxSample(samples, func(s storage.Sample) int { return s.GoRSSKB })),
		metricText(avgSample(samples, func(s storage.Sample) int { return s.GoCPUPct })),
		metricText(maxSample(samples, func(s storage.Sample) int { return s.GoCPUPct })),
	}}
	return asciiTable(
		[]string{"Échantillons", "Pairs max", "RSS serveur moy", "RSS serveur max", "CPU serveur moy", "CPU serveur max"},
		rows,
	)
}

// metricsSampleTable lists the samples of the last hour, oldest first.
func metricsSampleTable(samples []storage.Sample) string {
	rows := make([][]string, 0, len(samples))
	for _, sample := range samples {
		rows = append(rows, []string{
			time.Unix(sample.TS, 0).Local().Format("2006-01-02 15:04:05"),
			strconv.Itoa(sample.Communities),
			strconv.Itoa(sample.Peers),
			strconv.Itoa(sample.AuthFailures),
			metricText(sample.GoRSSKB),
			metricText(sample.GoCPUPct),
		})
	}
	if len(rows) == 0 {
		rows = append(rows, []string{"—", "—", "—", "—", "—", "—"})
	}
	return asciiTable(
		[]string{"Heure", "Communautés", "Pairs", "Échecs auth", "RSS serveur", "CPU serveur"},
		rows,
	)
}

// maxSample returns the highest non-negative reading, or -1 when none exists.
func maxSample(samples []storage.Sample, pick func(storage.Sample) int) int {
	best := -1
	for _, sample := range samples {
		n := pick(sample)
		if n < 0 {
			continue
		}
		if n > best {
			best = n
		}
	}
	return best
}

// avgSample returns the rounded mean of non-negative readings, or -1 when none exists.
func avgSample(samples []storage.Sample, pick func(storage.Sample) int) int {
	sum, count := 0, 0
	for _, sample := range samples {
		n := pick(sample)
		if n < 0 {
			continue
		}
		sum += n
		count++
	}
	if count == 0 {
		return -1
	}
	return (sum + count/2) / count
}

// purgeMetrics drops old metric rows.
func (s *Server) purgeMetrics() {
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		// keep 30 days by default
		n, err := s.metrics.PurgeOlderThan(30)
		if err != nil {
			log.Printf("metrics purge: %v", err)
			continue
		}
		if n > 0 {
			log.Printf("purged %d old metrics samples", n)
		}
	}
}

// requireLocalAdmin refuses an operational route unless the visitor is local.
// The TCP peer must be this machine or the local proxy, and the address that
// clientIP reports must be loopback. Behind the proxy that address is the
// forwarded visitor, so an Internet client cannot read metrics or reload lists.
func requireLocalAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !localProxyPeer(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	ip := net.ParseIP(strings.Trim(clientIP(r), "[]"))
	if ip == nil || !ip.IsLoopback() {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

// handleMetrics returns recent metrics and anomalies.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if !requireLocalAdmin(w, r) {
		return
	}
	var recent, anomalies any
	if s.metrics != nil {
		recent, _ = s.metrics.Recent(100)
		anomalies, _ = s.metrics.Anomalies(24, 10)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"recent":    recent,
		"anomalies": anomalies,
	})
}

// handleServerInfo returns public server flags. Index-pressure details are
// included only for a signed, currently admitted creator request; an
// unauthenticated startup probe never receives them.
func (s *Server) handleServerInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	level, pct, _, _ := s.indexUse()
	info := map[string]any{
		"allow_create":          s.allowCreate,
		"community_items":       !s.communityItemsDisabled,
		"review_reported":       s.reviewReported,
		"filter_words":          s.filterWords,
		"hooks":                 !s.hooksDisabled,
		"files":                 !s.filesDisabled,
		"ollama":                s.ollama != nil && s.ollama.Enabled(),
		"ollama_up":             s.ollama != nil && s.ollama.Up(),
		"ollama_expert":         s.ollamaExpert != nil && s.ollamaExpert.Enabled(),
		"terms_sha256":          s.termsHash,
		"client_ports":          s.clientPorts.Pairs(),
		"voice":                 true,
		"voice_room_metadata":   s.voiceMetadataMode(),
		"voice_transcribe":      s.voiceTranscribeEnabled(),
		"themes_rev":            s.themeCatalogRev(),
		"peer_events_hold":      s.peerEventsHold(),
		"client_updates":        s.publishedClientUpdates(),
		"max_clients":           s.clientLimit(),
		"max_index_bytes":       s.indexBlobLimit(),
		"max_wall_record_bytes": s.wallRecordLimit(),
		"max_wall_chain_bytes":  s.wallChainLimit(),
		"max_wall_records":      s.wallCountLimit(),
		"version":               version.Current(),
		"compat":                protocol.Compat,
	}
	// The bot peer id is public so a report signed by the bot can show its
	// name and avatar. The private key stays on the server.
	if botPeer := s.botPeerID(); botPeer != "" {
		info["bot_peer"] = botPeer
	}
	q := r.URL.Query()
	authFields := []string{"community_id", "peer_id", "timestamp", "signature", "public_key", "community_signature"}
	authenticated := false
	for _, field := range authFields {
		if q.Get(field) != "" {
			authenticated = true
			break
		}
	}
	if authenticated {
		cid := q.Get("community_id")
		peerID := q.Get("peer_id")
		ts, err := strconv.ParseInt(q.Get("timestamp"), 10, 64)
		if err != nil || cid == "" || peerID == "" || q.Get("signature") == "" || q.Get("public_key") == "" || q.Get("community_signature") == "" {
			http.Error(w, "missing or invalid info credentials", http.StatusBadRequest)
			return
		}
		pub, sig, ok := parsePeerKey(q.Get("public_key"), q.Get("signature"))
		if !ok {
			http.Error(w, "bad public key or signature", http.StatusBadRequest)
			return
		}
		communitySig, err := base64.StdEncoding.DecodeString(q.Get("community_signature"))
		if err != nil {
			http.Error(w, "bad community signature", http.StatusBadRequest)
			return
		}
		c, ok := s.authorizeCommunityRead(w, r, cid, peerID, ts, []byte("info"), sig, communitySig, pub)
		if !ok {
			return
		}
		c.mu.RLock()
		if reason, status := s.admissionErrorLocked(c, peerID, time.Now().Unix()); status != 0 {
			c.mu.RUnlock()
			http.Error(w, reason, status)
			return
		}
		if s.creatorLocked(c, cid) != peerID {
			c.mu.RUnlock()
			http.Error(w, "creator only", http.StatusForbidden)
			return
		}
		c.mu.RUnlock()
		info["index_memory"] = level
		info["index_memory_percent"] = pct
		info["exposure"] = s.exposureCodes()
		info["exposure_port"] = s.exposureListenPort()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(info)
}

// handleAlert returns the last operational alert.
func (s *Server) handleAlert(w http.ResponseWriter, r *http.Request) {
	if !requireLocalAdmin(w, r) {
		return
	}
	alert := ""
	if s.store != nil {
		alert = s.store.GetSetting("last_alert", "")
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"alert": alert})
}

// handleBlocklistUpdate reloads the configured blocklists.
func (s *Server) handleBlocklistUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !requireLocalAdmin(w, r) {
		return
	}
	log.Println("manual blocklist update requested")
	s.reloadBlocklists(s.blockFile, s.blockExtra, s.blockAuto, s.allowPrivate, s.allowLoopback)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status": "reloaded",
	})
}
