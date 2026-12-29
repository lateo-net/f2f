//go:build linux

package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

// TestParseNvidiaSMIReadsCSV checks numeric units and quoted names.
func TestParseNvidiaSMIReadsCSV(t *testing.T) {
	raw := []byte("NVIDIA GeForce RTX 3080,42,10,1048576,8388608,75\n\"Name, with comma\",55,20,2048,4096,100\n")
	got, ok := parseNvidiaSMI(raw)
	if !ok {
		t.Fatal("CSV was not recognized")
	}
	for _, want := range []string{"NVIDIA GeForce RTX 3080", "42 °C", "10 %", "1.0 Mio / 8.0 Mio", "Name, with comma", "55 °C"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
}

// TestFormatGPUJSONDropsProcesses checks that process command lines never reach
// the normalized GPU reply.
func TestFormatGPUJSONDropsProcesses(t *testing.T) {
	raw := []byte(`[{"name":"GPU 0","temperature.gpu":42,"utilization.gpu":10,"memory.used":1024,"memory.total":2048,"processes":[{"cmdline":"secret-token","name":"secret"}]}]`)
	got, ok := formatGPUJSON(raw, "gpustat")
	if !ok {
		t.Fatal("JSON was not recognized")
	}
	if !strings.Contains(got, "42 °C") || !strings.Contains(got, "1.0 Kio / 2.0 Kio") {
		t.Fatalf("missing GPU figures: %q", got)
	}
	if strings.Contains(got, "secret-token") || strings.Contains(got, "secret") {
		t.Fatalf("process data leaked: %q", got)
	}
}

// TestFormatGPUTextReadsAMDOutput checks key/value AMD text parsing.
func TestFormatGPUTextReadsAMDOutput(t *testing.T) {
	raw := []byte("GPU 0:\n  Name: AMD Radeon\n  Temperature: 55 C\n  GPU Use: 20 %\n  Memory Use: 1 GiB\n")
	got, ok := formatGPUText(raw, "amd-smi")
	if !ok {
		t.Fatal("AMD text was not recognized")
	}
	for _, want := range []string{"AMD Radeon", "55 C", "20 %", "1 GiB"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
}

// TestGPUStatusFallsThroughTools checks that an invalid nvtop response does not
// prevent a later nvidia-smi reading from being used.
func TestGPUStatusFallsThroughTools(t *testing.T) {
	previousRun, previousKernel := runInfoCommand, kernelGPUStatusFunc
	t.Cleanup(func() {
		runInfoCommand = previousRun
		kernelGPUStatusFunc = previousKernel
	})
	runInfoCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "nvtop" {
			return []byte("not json"), nil
		}
		if name == "nvidia-smi" {
			return []byte("GPU,42,10,1024,2048,75\n"), nil
		}
		return nil, exec.ErrNotFound
	}
	kernelGPUStatusFunc = func() string { return "" }
	got := gpuStatus()
	if !strings.Contains(got, "nvidia-smi") || !strings.Contains(got, "42 °C") {
		t.Fatalf("later GPU tool was not used: %q", got)
	}
}
