package main

import (
	"encoding/json"
	"log"
	"net/http"
	"time"
)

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

// requireLocalAdmin refuses an operational route unless the TCP peer is local.
// Metrics, alerts, and a blocklist reload are for the administrator on this
// machine or behind the local proxy. A visitor on the Internet cannot call them.
func requireLocalAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !localProxyPeer(r) {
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

// handleServerInfo returns the public server flags a client reads at startup.
func (s *Server) handleServerInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	level, pct, _, _ := s.indexUse()
	json.NewEncoder(w).Encode(map[string]any{
		"allow_create":         s.allowCreate,
		"review_reported":      s.reviewReported,
		"filter_words":         s.filterWords,
		"index_memory":         level,
		"index_memory_percent": pct,
		"ollama":               s.ollama.Enabled(),
		"ollama_up":            s.ollama.Up(),
		"ollama_expert":        s.ollamaExpert != nil && s.ollamaExpert.Enabled(),
		"terms_sha256":         s.termsHash,
		"client_ports":         s.clientPorts.Pairs(),
		"themes_rev":           s.themeCatalogRev(),
		"peer_events_hold":     s.peerEventsHold(),
	})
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
	s.reloadBlocklists(s.blockFile, s.blockExtra, s.blockAuto, s.allowPrivate)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status": "reloaded",
	})
}
