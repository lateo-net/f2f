//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isolateConfigEnv clears the variables that would otherwise change a table
// built from a temporary JSON file.
func isolateConfigEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"OLLAMA_URL", "OLLAMA_MODEL", "OLLAMA_EXPERT_MODEL", "OLLAMA_TRANSCRIBE_MODEL",
		"OLLAMA_NUM_CTX", "OLLAMA_EXPERT_NUM_CTX", "OLLAMA_DECISION_NUM_CTX", "OLLAMA_TRANSCRIBE_NUM_CTX",
		"F2F_MOD", "F2F_BLOCKLIST", "F2F_IP_WHITELIST", "F2F_DB", "F2F_LISTEN",
		"F2F_PROXY_TOKEN", "F2F_MOD_PROMPT", "F2F_AUTO_BLUETACK", "F2F_ALLOW_LOOPBACK",
		"F2F_COMMUNITY_ITEMS", "F2F_SILENCE_MINUTES", "F2F_MAX_CLIENTS", "F2F_INDEX_TTL_HOURS",
		"F2F_METRICS_INTERVAL_MINUTES", "F2F_CLIENT_UPDATES", "F2F_CLIENT_UPDATE_SOURCE",
		"F2F_CLIENT_UPDATE_CHANNEL", "F2F_CLIENT_UPDATE_FORGE", "F2F_CLIENT_UPDATE_URL",
		"F2F_CLIENT_UPDATE_BRANCH", "F2F_CLIENT_UPDATE_ALLOW_HTTP", "F2F_CLIENT_UPDATE_AUTO_CHECK",
		"F2F_CLIENT_UPDATE_AUTO_INSTALL", "F2F_SERVER_UPDATES", "F2F_SERVER_UPDATE_SOURCE",
		"F2F_SERVER_UPDATE_CHANNEL", "F2F_SERVER_UPDATE_FORGE", "F2F_SERVER_UPDATE_URL",
		"F2F_SERVER_UPDATE_ALLOW_HTTP",
	} {
		t.Setenv(name, os.Getenv(name))
		os.Unsetenv(name)
	}
}

// TestConfigShowPrintsActiveValues checks the effective table, including an
// environment override, and that the proxy token itself stays hidden.
func TestConfigShowPrintsActiveValues(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("COLUMNS", "80")
	path := filepath.Join(t.TempDir(), "server.json")
	body := []byte(`{"listen":":9090","allow_create":true,"proxy_token":"secret-token","terms":""}`)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("F2F_LISTEN", "127.0.0.1:8080")
	cfg, err := loadEffectiveConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	table := formatConfigShow(cfg)
	if !strings.Contains(table, "| Paramètre") || !strings.Contains(table, "| Valeur") || !strings.Contains(table, "+") {
		t.Fatalf("missing ASCII header: %s", table)
	}
	if strings.Contains(table, "| --- |") {
		t.Fatalf("markdown table remained: %s", table)
	}
	if !strings.Contains(table, "| listen") || !strings.Contains(table, "127.0.0.1:8080") {
		t.Fatalf("listen override missing: %s", table)
	}
	if !strings.Contains(table, "| allow_create") || !strings.Contains(table, "true") {
		t.Fatalf("allow_create missing: %s", table)
	}
	if !strings.Contains(table, "| proxy_token") || !strings.Contains(table, "défini") || strings.Contains(table, "secret-token") {
		t.Fatalf("proxy token leaked or missing: %s", table)
	}
	if !strings.Contains(table, "| terms") || !strings.Contains(table, "aucune") {
		t.Fatalf("disabled terms missing: %s", table)
	}
}

// TestConfigSafetyPrintsModeratorWarnings checks that the safety table reuses
// the moderator warning text and severity.
func TestConfigSafetyPrintsModeratorWarnings(t *testing.T) {
	isolateConfigEnv(t)
	t.Setenv("COLUMNS", "80")
	prev := inspectFirewallPort
	inspectFirewallPort = func(port int) firewallPort {
		return firewallPort{port: port, known: true, blocked: false}
	}
	t.Cleanup(func() { inspectFirewallPort = prev })
	path := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(path, []byte(`{"listen":":8080","allow_create":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadEffectiveConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	table := formatConfigSafety(cfg)
	if !strings.Contains(table, "| Gravité") || !strings.Contains(table, "| Avertissement") || !strings.Contains(table, "+") {
		t.Fatalf("missing ASCII header: %s", table)
	}
	if strings.Contains(table, "| --- |") {
		t.Fatalf("markdown table remained: %s", table)
	}
	if !strings.Contains(table, "Élevé") || !strings.Contains(table, "Le serveur écoute hors de la boucle locale.") {
		t.Fatalf("public listen warning missing: %s", table)
	}
	if !strings.Contains(table, "Le pare-feu ne bloque pas le port 8080 du serveur.") {
		t.Fatalf("open port warning missing: %s", table)
	}
	if !strings.Contains(table, "Faible") || !strings.Contains(table, "La création de communautés est autorisée.") {
		t.Fatalf("allow_create warning missing: %s", table)
	}
}

// TestConfigCommandsRequireAFile checks the usage errors of the read-only commands.
func TestConfigCommandsRequireAFile(t *testing.T) {
	if err := runConfigCommand([]string{"show"}, ""); err == nil || !strings.Contains(err.Error(), "config show") {
		t.Fatalf("show without config: %v", err)
	}
	if err := runConfigCommand([]string{"safety"}, ""); err == nil || !strings.Contains(err.Error(), "config safety") {
		t.Fatalf("safety without config: %v", err)
	}
	if err := runConfigCommand([]string{"unknown"}, "server.json"); err == nil {
		t.Fatal("unknown config command accepted")
	}
}

// TestLoadEffectiveConfigRefusesBrokenJSON checks that a damaged file is not
// replaced by the built-in defaults in the administrator tables.
func TestLoadEffectiveConfigRefusesBrokenJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(path, []byte(`{"listen":`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadEffectiveConfig(path); err == nil {
		t.Fatal("broken json accepted")
	}
}
