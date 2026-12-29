//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadConfigMalformedUsesDefaults checks that a parse error cannot leave
// fields from the rejected document in the active configuration.
func TestLoadConfigMalformedUsesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	body := []byte(`{"listen":":9999","max_clients":"not-a-number","allow_create":true}`)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(path)
	if cfg.Listen != ":8080" || cfg.MaxClients != defaultMaxClients || cfg.AllowCreate {
		t.Fatalf("partially parsed config was returned: %+v", cfg)
	}
}

// TestLoadConfigAllowLoopback checks that loopback access is opt-in in JSON and
// remains disabled when the option is absent.
func TestLoadConfigAllowLoopback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(path, []byte(`{"allow_loopback":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if !loadConfig(path).AllowLoopback {
		t.Fatal("allow_loopback=true was not loaded")
	}
	if loadConfig("").AllowLoopback {
		t.Fatal("loopback access must be disabled by default")
	}
}

// TestLoadConfigAllowPrivate checks the secure default and explicit opt-in.
func TestLoadConfigAllowPrivate(t *testing.T) {
	if loadConfig("").AllowPrivate {
		t.Fatal("allow_private must default to false")
	}
	tests := []struct {
		name string
		body string
		want bool
	}{
		{name: "omitted", body: `{}`, want: false},
		{name: "enabled", body: `{"allow_private":true}`, want: true},
		{name: "disabled", body: `{"allow_private":false}`, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "server.json")
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			if got := loadConfig(path).AllowPrivate; got != tc.want {
				t.Fatalf("allow_private = %v, want %v", got, tc.want)
			}
		})
	}
}
