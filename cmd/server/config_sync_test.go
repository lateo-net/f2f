//go:build linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"f2f/internal/update"
)

func TestSyncConfigAddsMissingKeysAndKeepsUnknown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	original := []byte("{\n  \"listen\": \":9090\",\n  \"db\": \"$HOME/f2f/f2f.db\",\n  \"allow_private\": true,\n  \"legacy_option\": true\n}\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := syncConfigFile(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Wrote || !containsAll(result.Added, "server_updates", "filter_words", "terms", "metrics_interval_minutes", "max_index_kib", "max_wall_record_kib", "max_wall_chain_kib", "max_wall_records") {
		t.Fatalf("added %+v", result)
	}
	if len(result.Unknown) != 1 || result.Unknown[0] != "legacy_option" {
		t.Fatalf("unknown %+v", result.Unknown)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"listen": ":9090"`) || !strings.Contains(string(body), `"db": "$HOME/f2f/f2f.db"`) {
		t.Fatalf("existing values changed: %s", body)
	}
	if !strings.Contains(string(body), `"legacy_option": true`) {
		t.Fatalf("unknown key dropped: %s", body)
	}
	if !strings.Contains(string(body), `"filter_words": true`) {
		t.Fatalf("filter_words default missing: %s", body)
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatal(err)
	}
	var terms string
	if err := json.Unmarshal(parsed["terms"], &terms); err != nil || terms != defaultTerms {
		t.Fatalf("terms %q %v", terms, err)
	}
	var client update.Config
	if err := json.Unmarshal(parsed["client_updates"], &client); err != nil {
		t.Fatal(err)
	}
	if client.Channel != "" || client.Forge != update.ForgeForgejo || client.URL != "" {
		t.Fatalf("client updates %+v", client)
	}
	var server update.Config
	if err := json.Unmarshal(parsed["server_updates"], &server); err != nil {
		t.Fatal(err)
	}
	if server.Channel != update.ChannelStable || server.Forge != update.ForgeForgejo {
		t.Fatalf("server updates %+v", server)
	}
	prev, err := os.ReadFile(path + ".prev")
	if err != nil || string(prev) != string(original) {
		t.Fatalf("prev %q %v", prev, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("mode %v %v", info.Mode(), err)
	}
	listenAt := strings.Index(string(body), `"listen"`)
	legacyAt := strings.Index(string(body), `"legacy_option"`)
	addedAt := strings.Index(string(body), `"server_updates"`)
	if listenAt < 0 || legacyAt < listenAt || addedAt < legacyAt {
		t.Fatalf("key order: %s", body)
	}
}

func TestSyncConfigLeavesCompleteFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	defaults := configFileDefaults(false)
	body, err := defaults.indent()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := syncConfigFile(path, true)
	if err != nil || result.Wrote || len(result.Added) != 0 {
		t.Fatalf("complete file rewritten: %+v %v", result, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(body) {
		t.Fatalf("file changed: %s", got)
	}
}

func TestSyncConfigRefusesInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	original := []byte(`{"listen":`)
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := syncConfigFile(path, true); err == nil {
		t.Fatal("invalid json accepted")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(original) {
		t.Fatalf("invalid file changed: %s", got)
	}
}

func TestCompleteNestedClientUpdatesKeepsFreeChannel(t *testing.T) {
	body := []byte(`{"allow_private":false,"client_updates":{"source":"forge","url":"https://github.com/lateo-net/f2f"}}`)
	out, result, err := completeConfigJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	if !containsAll(result.Added, "client_updates.enabled", "client_updates.allow_http") {
		t.Fatalf("nested added %+v", result.Added)
	}
	for _, key := range result.Added {
		if key == "client_updates.channel" {
			t.Fatal("free client channel was locked")
		}
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatal(err)
	}
	var client map[string]any
	if err := json.Unmarshal(parsed["client_updates"], &client); err != nil {
		t.Fatal(err)
	}
	if _, ok := client["channel"]; ok {
		t.Fatalf("channel written: %+v", client)
	}
}

// containsAll reports whether every want is present in got.
func containsAll(got []string, want ...string) bool {
	have := map[string]bool{}
	for _, item := range got {
		have[item] = true
	}
	for _, item := range want {
		if !have[item] {
			return false
		}
	}
	return true
}
