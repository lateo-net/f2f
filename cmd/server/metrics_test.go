//go:build linux

package main

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"f2f/internal/bot"
	"f2f/internal/storage"
)

// TestProxyHangupIsIgnored checks that a local reverse proxy keeps the server alive on SIGHUP.
func TestProxyHangupIsIgnored(t *testing.T) {
	if !proxyHangupIgnored(true, syscall.SIGHUP) {
		t.Fatal("proxy hangup should be ignored")
	}
	if proxyHangupIgnored(false, syscall.SIGHUP) || proxyHangupIgnored(true, syscall.SIGTERM) {
		t.Fatal("only a proxied hangup is ignored")
	}
}

// TestMetricsRecordedWithoutOllama checks that one monitor tick stores a sample
// when no LLM connector is configured.
func TestMetricsRecordedWithoutOllama(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.Open(filepath.Join(dir, "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	metrics, err := storage.OpenMetrics(filepath.Join(dir, "f2f.db.metrics"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { metrics.Close() })

	s := &Server{
		communities: map[string]*Community{
			"abcd": {peers: map[string]*PeerInfo{"peer": {}}},
		},
		ollama:  bot.New("", "ministral-3:3b"),
		store:   store,
		metrics: metrics,
		lockouts: map[string]*lockout{
			"8.8.8.8|abcd": {failures: 3},
		},
	}
	s.monitorTick()

	recent, err := metrics.Recent(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 1 {
		t.Fatalf("samples %d", len(recent))
	}
	if recent[0]["communities"] != 1 || recent[0]["peers"] != 1 || recent[0]["auth_failures"] != 3 {
		t.Fatalf("sample %#v", recent[0])
	}
	if rss, ok := recent[0]["go_rss_kb"].(int); !ok || rss <= 0 {
		t.Fatalf("server rss %#v", recent[0]["go_rss_kb"])
	}
	if store.GetSetting("last_alert", "") != "" {
		t.Fatalf("alert %q", store.GetSetting("last_alert", ""))
	}
}

// TestAuthAlertWithoutOllama checks the failure-rate alert used when no LLM
// connector is configured. The sample is still stored.
func TestAuthAlertWithoutOllama(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.Open(filepath.Join(dir, "f2f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	metrics, err := storage.OpenMetrics(filepath.Join(dir, "f2f.db.metrics"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { metrics.Close() })

	s := &Server{
		communities: map[string]*Community{},
		ollama:      bot.New("", ""),
		store:       store,
		metrics:     metrics,
		lockouts: map[string]*lockout{
			"8.8.8.8|abcd": {failures: 51},
		},
	}
	s.monitorTick()

	recent, err := metrics.Recent(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 1 || recent[0]["auth_failures"] != 51 {
		t.Fatalf("sample %#v", recent)
	}
	alert := store.GetSetting("last_alert", "")
	if !strings.Contains(alert, "High auth failure rate: 51") {
		t.Fatalf("alert %q", alert)
	}
}

// TestMetricsIntervalKeepsMultiplesOfEight checks the configurable sample period.
func TestMetricsIntervalKeepsMultiplesOfEight(t *testing.T) {
	if got := normalizeMetricsIntervalMinutes(16); got != 16 {
		t.Fatalf("16: %d", got)
	}
	if got := normalizeMetricsIntervalMinutes(8); got != 8 {
		t.Fatalf("8: %d", got)
	}
	if got := normalizeMetricsIntervalMinutes(5); got != defaultMetricsIntervalMinutes {
		t.Fatalf("5: %d", got)
	}
	if got := normalizeMetricsIntervalMinutes(0); got != defaultMetricsIntervalMinutes {
		t.Fatalf("0: %d", got)
	}
	if loadConfig("").MetricsIntervalMinutes != defaultMetricsIntervalMinutes {
		t.Fatalf("default %d", loadConfig("").MetricsIntervalMinutes)
	}
}

// TestMetricsReportPrintsTheFourWindows checks the admin table for each period.
func TestMetricsReportPrintsTheFourWindows(t *testing.T) {
	dir := t.TempDir()
	metrics, err := storage.OpenMetrics(filepath.Join(dir, "f2f.db.metrics"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { metrics.Close() })
	now := time.Now()
	metrics.Record(storage.Sample{
		TS: now.Add(-30 * time.Minute).Unix(), Communities: 1, Peers: 2,
		GoRSSKB: 4096, GoCPUPct: 3,
	})
	text, err := formatMetricsReport(metrics, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Dernière heure", "Dernières 24 heures", "Dernière semaine", "Dernier mois", "RSS serveur"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}
	if !strings.Contains(text, "+") || strings.Contains(text, "| --- |") {
		t.Fatalf("metrics tables are not ASCII: %s", text)
	}
}
