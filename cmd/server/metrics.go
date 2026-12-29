package main

import (
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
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
		"allow_create":     s.allowCreate,
		"community_items":  !s.communityItemsDisabled,
		"review_reported":  s.reviewReported,
		"filter_words":     s.filterWords,
		"ollama":           s.ollama.Enabled(),
		"ollama_up":        s.ollama.Up(),
		"ollama_expert":    s.ollamaExpert != nil && s.ollamaExpert.Enabled(),
		"terms_sha256":     s.termsHash,
		"client_ports":     s.clientPorts.Pairs(),
		"themes_rev":       s.themeCatalogRev(),
		"peer_events_hold": s.peerEventsHold(),
		"client_updates":   s.publishedClientUpdates(),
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
