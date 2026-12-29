//go:build linux

package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// resetSmartStatusForTest clears the global SMART cache between tests.
func resetSmartStatusForTest() {
	smartStatusCache.mu.Lock()
	smartStatusCache.value = smartSnapshot{}
	smartStatusCache.updated = time.Time{}
	smartStatusCache.mu.Unlock()
}

// TestSmartStatusIsBoundedAndPrivate checks the public summary, creator detail,
// command bound, and absence of device paths in the response.
func TestSmartStatusIsBoundedAndPrivate(t *testing.T) {
	previous := runInfoCommand
	resetSmartStatusForTest()
	t.Cleanup(func() {
		runInfoCommand = previous
		resetSmartStatusForTest()
	})
	calls := 0
	runInfoCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name != "smartctl" {
			return nil, exec.ErrNotFound
		}
		calls++
		if len(args) == 1 && args[0] == "--scan" {
			return []byte("/dev/sda -d sat # ATA disk\n/dev/nvme0 -d nvme # NVMe disk\n"), nil
		}
		if len(args) == 3 && args[0] == "-H" && args[1] == "-A" {
			if args[2] == "/dev/sda" {
				return []byte("SMART overall-health self-assessment test result: PASSED\nTemperature_Celsius 0x0002 064 064 050 Pre-fail Always - 42\nReallocated_Sector_Ct 0x0003 100 100 010 Pre-fail Always - 0\nCurrent_Pending_Sector 0x0012 100 100 000 Old_age Always - 2\n"), nil
			}
			return []byte("SMART overall-health self-assessment test result: PASSED\nTemperature: 55 Celsius\n"), nil
		}
		return nil, exec.ErrNotFound
	}

	s := &Server{}
	public := s.smartStatus(false)
	if !strings.Contains(public, "SMART : ok (2 disque(s))") {
		t.Fatalf("public summary: %q", public)
	}
	if strings.Contains(public, "SMART disque") || strings.Contains(public, "/dev/") {
		t.Fatalf("public reply contains private detail: %q", public)
	}
	detail := s.smartStatus(true)
	for _, want := range []string{"SMART : ok (2 disque(s))", "SMART disque 1", "42 °C", "secteurs en attente 2", "SMART disque 2", "55 °C"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("missing %q in %q", want, detail)
		}
	}
	if strings.Contains(detail, "/dev/") || strings.Contains(detail, "serial") {
		t.Fatalf("detail contains a device identifier: %q", detail)
	}
	if calls != 3 {
		t.Fatalf("cached reads made %d smartctl calls, want 3", calls)
	}
}

// TestSmartStatusUnavailableIsExplicit checks that missing smartctl data is
// visible as unavailable rather than silently disappearing from /status.
func TestSmartStatusUnavailableIsExplicit(t *testing.T) {
	previous := runInfoCommand
	resetSmartStatusForTest()
	t.Cleanup(func() {
		runInfoCommand = previous
		resetSmartStatusForTest()
	})
	runInfoCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return nil, exec.ErrNotFound
	}
	if got := readSmartStatus(); got.summary != "" || got.detail != "" {
		t.Fatalf("unavailable SMART produced a reading: %+v", got)
	}
	if got := (&Server{}).smartStatus(false); !strings.Contains(got, "SMART : indisponible") {
		t.Fatalf("unavailable SMART is not visible: %q", got)
	}
}
