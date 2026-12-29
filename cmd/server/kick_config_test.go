//go:build linux

package main

import "testing"

// TestSilenceConfigDefaultAndEnvironment checks the default, environment
// override, and rejection of invalid silence durations.
func TestSilenceConfigDefaultAndEnvironment(t *testing.T) {
	cfg := loadConfig("")
	if cfg.SilenceMinutes != 30 {
		t.Fatalf("default silence minutes = %d", cfg.SilenceMinutes)
	}
	t.Setenv("F2F_SILENCE_MINUTES", "45")
	if err := applySilenceEnv(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.SilenceMinutes != 45 {
		t.Fatalf("environment silence minutes = %d", cfg.SilenceMinutes)
	}
	t.Setenv("F2F_SILENCE_MINUTES", "0")
	if err := applySilenceEnv(&cfg); err == nil {
		t.Fatal("zero silence duration was accepted")
	}
	t.Setenv("F2F_SILENCE_MINUTES", "not-a-number")
	if err := applySilenceEnv(&cfg); err == nil {
		t.Fatal("invalid silence duration was accepted")
	}
}
