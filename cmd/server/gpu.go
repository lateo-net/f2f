//go:build linux

package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"f2f/internal/markdown"
)

const (
	gpuStatusWait = 3 * time.Second
	maxGPURows    = 8
)

// kernelGPUStatusFunc is replaceable in tests so a unit test never depends on
// the host's GPU hardware.
var kernelGPUStatusFunc = kernelGPUStatus

// gpuReading is the safe, normalized subset of one GPU reading.
type gpuReading struct {
	Source      string
	Name        string
	Temperature string
	Utilization string
	Memory      string
	Power       string
	Detail      string
}

// gpuStatus tries each installed GPU tool in turn, then asks the kernel for
// hardware information. Only normalized fields are returned to the chat.
func gpuStatus() string {
	tools := []struct {
		name  string
		args  []string
		parse func([]byte) (string, bool)
	}{
		{name: "nvtop", args: []string{"-s"}, parse: formatGPUSnapshot},
		{name: "nvidia-smi", args: []string{"--query-gpu=name,temperature.gpu,utilization.gpu,memory.used,memory.total,power.draw", "--format=csv,noheader,nounits"}, parse: parseNvidiaSMI},
		{name: "amd-smi", args: []string{"show", "--json"}, parse: func(raw []byte) (string, bool) { return formatGPUJSON(raw, "amd-smi") }},
		{name: "amd-smi", args: []string{"show"}, parse: func(raw []byte) (string, bool) { return formatGPUText(raw, "amd-smi") }},
		{name: "gpustat", args: []string{"--json"}, parse: func(raw []byte) (string, bool) { return formatGPUJSON(raw, "gpustat") }},
	}
	ctx, cancel := context.WithTimeout(context.Background(), gpuStatusWait)
	defer cancel()
	for _, tool := range tools {
		if ctx.Err() != nil {
			break
		}
		out, _ := runInfoCommand(ctx, tool.name, tool.args...)
		if strings.TrimSpace(string(out)) == "" {
			continue
		}
		summary, ok := tool.parse(out)
		if ok && summary != "" && summary != "Aucun GPU repéré." {
			return clipInfo(summary)
		}
	}
	if ctx.Err() == nil {
		if summary := kernelGPUStatusFunc(); summary != "" {
			return clipInfo(summary)
		}
	}
	return "Aucun GPU repéré ou information GPU système disponible."
}

// formatGPUReadings renders normalized readings as a bounded Markdown table.
func formatGPUReadings(rows []gpuReading) string {
	seen := make(map[string]bool)
	tableRows := make([][]string, 0, len(rows))
	for _, row := range rows {
		key := row.Source + "\x00" + row.Name + "\x00" + row.Detail
		if seen[key] {
			continue
		}
		seen[key] = true
		tableRows = append(tableRows, []string{
			blank(row.Source), blank(row.Name), blank(row.Temperature),
			blank(row.Utilization), blank(row.Memory), blank(row.Power), blank(row.Detail),
		})
		if len(tableRows) >= maxGPURows {
			break
		}
	}
	if len(tableRows) == 0 {
		return ""
	}
	return markdown.Table(
		[]string{"Source", "Appareil", "Température", "Utilisation", "Mémoire", "Puissance", "Détails"},
		tableRows,
	)
}

// gpuReadingHasMetric reports whether a text reading contains useful GPU data.
func gpuReadingHasMetric(row gpuReading) bool {
	return row.Temperature != "" || row.Utilization != "" || row.Memory != "" || row.Power != "" || row.Detail != ""
}

// parseNvidiaSMI reads the CSV produced by the fixed nvidia-smi query.
func parseNvidiaSMI(raw []byte) (string, bool) {
	var rows []gpuReading
	records, _ := csv.NewReader(strings.NewReader(string(raw))).ReadAll()
	for _, fields := range records {
		if len(fields) < 6 {
			continue
		}
		name := strings.TrimSpace(fields[0])
		if name == "" {
			name = "GPU"
		}
		rows = append(rows, gpuReading{
			Source:      "nvidia-smi",
			Name:        name,
			Temperature: gpuWithUnit(fields[1], "°C"),
			Utilization: gpuWithUnit(fields[2], "%"),
			Memory:      formatGPUMemory(fields[3], fields[4]),
			Power:       gpuWithUnit(fields[5], "W"),
		})
	}
	return formatGPUReadings(rows), len(rows) > 0
}

// formatGPUJSON reads gpustat and amd-smi JSON without retaining processes or
// command lines. Both array and wrapped-object responses are accepted.
func formatGPUJSON(raw []byte, source string) (string, bool) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	var rows []gpuReading
	walkGPUJSON(value, source, &rows)
	return formatGPUReadings(rows), len(rows) > 0
}

// walkGPUJSON visits device objects while skipping process and command maps.
func walkGPUJSON(value any, source string, rows *[]gpuReading) {
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			walkGPUJSON(item, source, rows)
		}
	case map[string]any:
		if gpuProcessMap(typed) {
			return
		}
		if row, ok := gpuReadingFromMap(typed, source); ok {
			*rows = append(*rows, row)
			return
		}
		for key, child := range typed {
			if gpuIgnoredJSONKey(key) {
				continue
			}
			walkGPUJSON(child, source, rows)
		}
	}
}

// gpuProcessMap identifies process objects before their fields can be mistaken
// for GPU metrics.
func gpuProcessMap(m map[string]any) bool {
	for _, key := range []string{"pid", "cmdline", "command", "args", "arguments", "executable"} {
		if _, ok := m[key]; ok {
			return true
		}
	}
	return false
}

// gpuIgnoredJSONKey excludes process and command fields from JSON traversal.
func gpuIgnoredJSONKey(key string) bool {
	switch strings.ToLower(key) {
	case "processes", "process", "cmdline", "command", "args", "arguments", "executable", "pid":
		return true
	}
	return false
}

// gpuReadingFromMap extracts only whitelisted GPU fields from one JSON object.
func gpuReadingFromMap(m map[string]any, source string) (gpuReading, bool) {
	name := gpuMapValue(m, "name", "gpu_name", "device_name", "product_name")
	temperature := gpuMapValue(m, "temperature.gpu", "temperature", "temp", "gpu_temperature")
	utilization := gpuMapValue(m, "utilization.gpu", "utilization", "gpu_use", "gpu_utilization")
	used := gpuMapValue(m, "memory.used", "memory_used", "used_memory", "vram_used")
	total := gpuMapValue(m, "memory.total", "memory_total", "total_memory", "vram_total")
	power := gpuMapValue(m, "power.draw", "power", "power_usage")
	detail := gpuMapValue(m, "driver", "pci", "pci_slot", "bus", "card", "status")
	if memory, ok := m["memory"].(map[string]any); ok {
		used = gpuMapValue(memory, "used", "used_bytes")
		total = gpuMapValue(memory, "total", "total_bytes")
	}
	if temperature == "" && utilization == "" && used == "" && total == "" && power == "" {
		return gpuReading{}, false
	}
	if name == "" {
		name = "GPU"
	}
	return gpuReading{
		Source:      source,
		Name:        name,
		Temperature: gpuWithUnit(temperature, "°C"),
		Utilization: gpuWithUnit(utilization, "%"),
		Memory:      formatGPUMemory(used, total),
		Power:       gpuWithUnit(power, "W"),
		Detail:      detail,
	}, true
}

// gpuMapValue returns the first non-empty scalar value for one of keys.
func gpuMapValue(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := m[key]; ok {
			if text := gpuScalar(value); text != "" {
				return text
			}
		}
	}
	return ""
}

// gpuScalar converts JSON scalars and value/unit objects to display text.
func gpuScalar(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case json.Number:
		return typed.String()
	case bool:
		return strconv.FormatBool(typed)
	case map[string]any:
		if inner, ok := typed["value"]; ok {
			return strings.TrimSpace(gpuScalar(inner) + " " + gpuScalar(typed["unit"]))
		}
		if inner, ok := typed["val"]; ok {
			return strings.TrimSpace(gpuScalar(inner) + " " + gpuScalar(typed["unit"]))
		}
	}
	return ""
}

// formatGPUText reads key/value AMD text output, grouping rows by GPU headings.
func formatGPUText(raw []byte, source string) (string, bool) {
	var rows []gpuReading
	var current *gpuReading
	flush := func() {
		if current != nil && gpuReadingHasMetric(*current) {
			rows = append(rows, *current)
		}
		current = nil
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if gpuTextHeader(line) {
			flush()
			current = &gpuReading{Source: source, Name: "GPU"}
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if current == nil {
			current = &gpuReading{Source: source, Name: "GPU"}
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		switch {
		case key == "name" || key == "gpu name" || key == "device name" || key == "product name":
			current.Name = value
		case strings.Contains(key, "temperature") || key == "temp":
			current.Temperature = gpuWithUnit(value, "°C")
		case key == "gpu use" || strings.Contains(key, "utilization") || strings.Contains(key, "utilisation"):
			current.Utilization = gpuWithUnit(value, "%")
		case strings.Contains(key, "memory") || strings.Contains(key, "vram"):
			current.Memory = value
		case strings.Contains(key, "power"):
			current.Power = gpuWithUnit(value, "W")
		case key == "driver" || strings.Contains(key, "pci") || key == "bus" || key == "card" || key == "status":
			current.Detail = value
		}
	}
	flush()
	return formatGPUReadings(rows), len(rows) > 0
}

// gpuTextHeader recognizes GPU 0 / card 0 headings without matching GPU Use.
func gpuTextHeader(line string) bool {
	lower := strings.ToLower(strings.TrimSpace(line))
	for _, prefix := range []string{"gpu", "card"} {
		if !strings.HasPrefix(lower, prefix) {
			continue
		}
		rest := strings.TrimSpace(lower[len(prefix):])
		if rest != "" && (rest[0] == ':' || (rest[0] >= '0' && rest[0] <= '9')) {
			return true
		}
	}
	return false
}

// gpuWithUnit adds a unit only when value is a bare number.
func gpuWithUnit(value, unit string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if _, err := strconv.ParseFloat(value, 64); err == nil {
		return value + " " + unit
	}
	return value
}

// formatGPUMemory formats byte counts when both values are numeric.
func formatGPUMemory(used, total string) string {
	u, uok := gpuBytes(used)
	t, tok := gpuBytes(total)
	if uok && tok && t > 0 {
		return formatRAM(u) + " / " + formatRAM(t)
	}
	if strings.TrimSpace(used) != "" && strings.TrimSpace(total) != "" {
		return strings.TrimSpace(used) + " / " + strings.TrimSpace(total)
	}
	if strings.TrimSpace(used) != "" {
		return strings.TrimSpace(used)
	}
	return strings.TrimSpace(total)
}

// gpuBytes parses a byte count with an optional binary unit.
func gpuBytes(value string) (int64, bool) {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) == 0 {
		return 0, false
	}
	number, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || number < 0 {
		return 0, false
	}
	multiplier := float64(1)
	if len(fields) > 1 {
		switch strings.ToLower(fields[1]) {
		case "kib", "kb", "ko":
			multiplier = 1 << 10
		case "mib", "mb", "mo":
			multiplier = 1 << 20
		case "gib", "gb", "go":
			multiplier = 1 << 30
		case "tib", "tb", "to":
			multiplier = 1 << 40
		case "b", "octet", "octets":
			multiplier = 1
		default:
			return 0, false
		}
	}
	return int64(number * multiplier), true
}
