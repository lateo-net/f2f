//go:build linux

package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	smartStatusTTL   = 30 * time.Second
	smartCommandWait = time.Second
	maxSmartDevices  = 2
)

// smartSnapshot contains the public summary and the creator-only detail.
type smartSnapshot struct {
	summary string
	detail  string
}

var smartStatusCache struct {
	mu      sync.Mutex
	value   smartSnapshot
	updated time.Time
}

// smartStatus returns a cached SMART reading, including an explicit unavailable
// summary when no data is accessible. Detailed attributes are returned only when
// detailed is true; device names and raw command output stay private.
func (s *Server) smartStatus(detailed bool) string {
	smartStatusCache.mu.Lock()
	defer smartStatusCache.mu.Unlock()
	if !smartStatusCache.updated.IsZero() && time.Since(smartStatusCache.updated) < smartStatusTTL {
		return smartStatusCache.value.text(detailed)
	}
	smartStatusCache.value = readSmartStatus()
	if smartStatusCache.value.summary == "" {
		// Make an unavailable reading visible instead of silently omitting SMART.
		smartStatusCache.value.summary = "SMART : indisponible"
	}
	smartStatusCache.updated = time.Now()
	return smartStatusCache.value.text(detailed)
}

// text selects the public summary or the summary with creator-only details.
func (v smartSnapshot) text(detailed bool) string {
	if v.summary == "" {
		return ""
	}
	if detailed && v.detail != "" {
		return v.summary + "\n" + v.detail
	}
	return v.summary
}

// readSmartStatus discovers disks with smartctl and reads a bounded set of
// health attributes. It returns no reading when smartctl or the disks are absent.
func readSmartStatus() smartSnapshot {
	ctx, cancel := context.WithTimeout(context.Background(), smartCommandWait)
	out, _ := runInfoCommand(ctx, "smartctl", "--scan")
	cancel()
	devices := smartDevices(string(out))
	if len(devices) == 0 {
		scanCtx, scanCancel := context.WithTimeout(context.Background(), smartCommandWait)
		out, _ = runInfoCommand(scanCtx, "smartctl", "--scan-open")
		scanCancel()
		devices = smartDevices(string(out))
	}
	if len(devices) == 0 {
		return smartSnapshot{}
	}

	var details []string
	alerts, unknown := 0, 0
	for i, device := range devices {
		ctx, cancel := context.WithTimeout(context.Background(), smartCommandWait)
		out, _ := runInfoCommand(ctx, "smartctl", "-H", "-A", device)
		cancel()
		reading := parseSmartReading(string(out))
		if !reading.valid() {
			retryCtx, retryCancel := context.WithTimeout(context.Background(), smartCommandWait)
			out, _ = runInfoCommand(retryCtx, "smartctl", "-a", device)
			retryCancel()
			reading = parseSmartReading(string(out))
		}
		if !reading.valid() {
			continue
		}
		switch reading.health {
		case "alerte":
			alerts++
		case "":
			unknown++
		}
		details = append(details, reading.line(i+1))
	}
	if len(details) == 0 {
		return smartSnapshot{}
	}
	overall := "ok"
	if alerts > 0 {
		overall = "alerte"
	} else if unknown > 0 {
		overall = "état inconnu"
	}
	return smartSnapshot{
		summary: fmt.Sprintf("SMART : %s (%d disque(s))", overall, len(details)),
		detail:  strings.Join(details, "\n"),
	}
}

// smartDevices extracts device paths from smartctl --scan output. The paths are
// used only as command arguments and are never included in a bot response.
func smartDevices(output string) []string {
	var devices []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		device := fields[0]
		if !strings.HasPrefix(device, "/dev/") || strings.Contains(device, "..") || strings.ContainsAny(device, "\x00\r\n\t") || seen[device] {
			continue
		}
		seen[device] = true
		devices = append(devices, device)
		if len(devices) >= maxSmartDevices {
			break
		}
	}
	return devices
}

// smartReading is the small, non-sensitive subset of a smartctl reading.
type smartReading struct {
	health        string
	temperature   string
	reallocated   string
	pending       string
	uncorrectable string
}

// valid reports whether at least one safe SMART value was found.
func (r smartReading) valid() bool {
	return r.health != "" || r.temperature != "" || r.reallocated != "" || r.pending != "" || r.uncorrectable != ""
}

// line formats one disk without its device path, serial number, or model.
func (r smartReading) line(index int) string {
	health := r.health
	if health == "" {
		health = "inconnue"
	} else {
		health = "santé " + health
	}
	parts := []string{health}
	if r.temperature != "" {
		parts = append(parts, "température "+r.temperature+" °C")
	}
	if r.reallocated != "" {
		parts = append(parts, "secteurs réalloués "+r.reallocated)
	}
	if r.pending != "" {
		parts = append(parts, "secteurs en attente "+r.pending)
	}
	if r.uncorrectable != "" {
		parts = append(parts, "secteurs non corrigeables "+r.uncorrectable)
	}
	return fmt.Sprintf("SMART disque %d : %s", index, strings.Join(parts, ", "))
}

// parseSmartReading extracts only numeric attributes and the overall health.
func parseSmartReading(output string) smartReading {
	return smartReading{
		health:        smartHealth(output),
		temperature:   smartTemperature(output),
		reallocated:   smartMetric(output, "reallocated_sector", "reallocated sector", "reallocated sectors"),
		pending:       smartMetric(output, "current_pending_sector", "current pending sector", "pending_sector", "pending sector"),
		uncorrectable: smartMetric(output, "offline_uncorrectable", "offline uncorrectable", "uncorrectable_sector", "uncorrectable sector"),
	}
}

// smartHealth reads the overall health line, ignoring unrelated SMART output.
func smartHealth(output string) string {
	for _, line := range strings.Split(output, "\n") {
		lower := strings.ToLower(line)
		if !strings.Contains(lower, "overall-health") && !strings.Contains(lower, "smart health status") {
			continue
		}
		if strings.Contains(lower, "fail") {
			return "alerte"
		}
		if strings.Contains(lower, "pass") || strings.Contains(lower, "ok") {
			return "ok"
		}
	}
	return ""
}

// smartTemperature reads the raw temperature value printed by smartctl. ATA
// normalized values and hexadecimal flags are skipped; an unknown raw value is
// left empty instead of being replaced by a normalized figure.
func smartTemperature(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(strings.ToLower(line), "temperature") {
			continue
		}
		fields := strings.Fields(line)
		for i := len(fields) - 1; i >= 0; i-- {
			token := strings.Trim(fields[i], ",:()[]{}%")
			if token == "-" {
				return ""
			}
			if value, err := strconv.ParseInt(token, 10, 64); err == nil {
				return strconv.FormatInt(value, 10)
			}
		}
	}
	return ""
}

// smartMetric reads the raw value at the end of a SMART attribute line.
func smartMetric(output string, labels ...string) string {
	for _, line := range strings.Split(output, "\n") {
		lower := strings.ToLower(line)
		match := false
		for _, label := range labels {
			if strings.Contains(lower, label) {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		token := strings.Trim(fields[len(fields)-1], ",:()[]{}%")
		if value, err := strconv.ParseInt(token, 10, 64); err == nil {
			return strconv.FormatInt(value, 10)
		}
	}
	return ""
}
